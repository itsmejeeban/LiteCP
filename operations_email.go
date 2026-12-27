package main

import (
	"fmt"
	"html/template"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
	"time"
)

func writeAlertBodies(parts *multipart.Writer, server alertServer, now time.Time, alerts []operationsAlert) error {
	sent := now.Format("02 Jan 2006, 15:04 UTC")
	var plain, html strings.Builder
	fmt.Fprintf(&plain, "LiteCP administrator notification\nSent %s\n\nServer hostname: %s\nServer IP: %s\n\n", sent, server.Hostname, server.IP)
	for _, alert := range alerts {
		fmt.Fprintf(&plain, "[%s] %s\n%s\n", alert.Severity, alert.Title, alert.Detail)
		if alert.Route != "" {
			fmt.Fprintf(&plain, "Panel section: %s\n", alert.Route)
		}
		plain.WriteString("\n")
	}
	data := struct {
		Server alertServer
		Sent   string
		Alerts []operationsAlert
	}{server, sent, alerts}
	if err := alertEmailHTML.Execute(&html, data); err != nil {
		return err
	}
	for _, part := range []struct{ kind, content string }{
		{"text/plain", plain.String()},
		{"text/html", html.String()},
	} {
		writer, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.kind + "; charset=UTF-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return err
		}
		encoded := quotedprintable.NewWriter(writer)
		if _, err := encoded.Write([]byte(part.content)); err != nil {
			return err
		}
		if err := encoded.Close(); err != nil {
			return err
		}
	}
	return nil
}

var alertEmailHTML = template.Must(template.New("administrator").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>LiteCP administrator notification</title></head>
<body style="margin:0;background:#f0f4f8;font-family:Arial,Helvetica,sans-serif;color:#15263b">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="background:#f0f4f8">
<tr><td align="center" style="padding:28px 12px">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="max-width:600px;background:#ffffff;border:1px solid #dbe3eb;border-radius:12px">
<tr><td style="background:#10243f;color:#ffffff;padding:20px 24px;border-radius:11px 11px 0 0;border-top:4px solid #13b8cf">
<strong style="font-size:23px;letter-spacing:-1px">Lite<span style="color:#63e2ee">CP</span></strong>
<span style="font-size:14px;color:#d6e4f3;padding-left:12px">Administrator notification</span>
</td></tr>
<tr><td style="padding:20px 24px;background:#f7fafc;word-break:break-word">
<div style="font-size:12px;font-weight:bold;color:#48627d;letter-spacing:1px">SERVER HOSTNAME</div>
<div style="font-size:19px;font-weight:bold;line-height:26px;margin:4px 0 8px;overflow-wrap:anywhere">{{.Server.Hostname}}</div>
<div style="font-size:14px;color:#425873">Server IP &nbsp; <span style="font-family:Consolas,monospace;color:#15263b">{{.Server.IP}}</span></div>
</td></tr>
{{range .Alerts}}
<tr><td style="padding:22px 24px;border-top:1px solid #e1e8f0;overflow-wrap:anywhere;word-break:break-word">
{{if eq .Severity "critical"}}<span style="background:#fee2e2;color:#991b1b;border-radius:5px;padding:4px 9px;font-size:12px;font-weight:bold">Critical</span>
{{else if eq .Severity "warning"}}<span style="background:#fef3c7;color:#854509;border-radius:5px;padding:4px 9px;font-size:12px;font-weight:bold">Warning</span>
{{else}}<span style="background:#dbeafe;color:#174896;border-radius:5px;padding:4px 9px;font-size:12px;font-weight:bold">Information</span>{{end}}
<h2 style="font-size:20px;line-height:26px;margin:12px 0 6px;color:#10243f">{{.Title}}</h2>
<p style="font-size:15px;line-height:23px;color:#344960;margin:0;white-space:pre-line">{{.Detail}}</p>
{{if .Route}}<p style="margin:14px 0 0;color:#48627d;font-size:13px">Panel section &nbsp; <strong>{{.Route}}</strong></p>{{end}}
</td></tr>{{end}}
<tr><td style="padding:16px 24px;border-top:1px solid #e1e8f0;color:#536880;font-size:12px">Sent by LiteCP &nbsp;&middot;&nbsp; {{.Sent}}</td></tr>
</table></td></tr></table></body></html>`))
