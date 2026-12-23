package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"time"
)

func privateFPMRequest(ctx context.Context, socket, script, directory string, input []byte) ([]byte, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if uid, err := unixPeerUID(conn); err != nil || uid != 0 {
		return nil, errors.New("private FPM socket peer could not be verified")
	}
	deadline := time.Now().Add(14 * time.Second)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return privateFPMExchange(conn, script, directory, input)
}

func privateFPMExchange(conn net.Conn, script, directory string, input []byte) ([]byte, error) {
	writeRecord := func(kind byte, payload []byte) error {
		var header [8]byte
		header[0], header[1], header[3] = 1, kind, 1
		binary.BigEndian.PutUint16(header[4:6], uint16(len(payload)))
		buffers := net.Buffers{header[:], payload}
		_, err := buffers.WriteTo(conn)
		return err
	}
	var params bytes.Buffer
	appendLength := func(length int) {
		if length < 128 {
			params.WriteByte(byte(length))
		} else {
			_ = binary.Write(&params, binary.BigEndian, uint32(length)|1<<31)
		}
	}
	for name, value := range map[string]string{
		"SCRIPT_FILENAME": script, "DOCUMENT_ROOT": directory, "REQUEST_METHOD": "POST",
		"CONTENT_TYPE": "application/json", "CONTENT_LENGTH": strconv.Itoa(len(input)),
		"SERVER_PROTOCOL": "HTTP/1.1", "REDIRECT_STATUS": "200", "LITECP_PRIVATE_CHECK": "1",
	} {
		appendLength(len(name))
		appendLength(len(value))
		params.WriteString(name)
		params.WriteString(value)
	}
	for _, record := range []struct {
		kind byte
		data []byte
	}{{1, []byte{0, 1, 0, 0, 0, 0, 0, 0}}, {4, params.Bytes()}, {4, nil}, {5, input}, {5, nil}} {
		if err := writeRecord(record.kind, record.data); err != nil {
			return nil, err
		}
	}
	var output bytes.Buffer
	remaining := 65536
	for {
		var header [8]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return nil, err
		}
		size := int(binary.BigEndian.Uint16(header[4:6]))
		padding := int(header[6])
		remaining -= 8 + size + padding
		if header[0] != 1 || binary.BigEndian.Uint16(header[2:4]) != 1 || remaining < 0 {
			return nil, errors.New("invalid private FastCGI response")
		}
		payload := make([]byte, size+padding)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return nil, err
		}
		switch header[1] {
		case 6:
			output.Write(payload[:size])
		case 7:
			// Never expose PHP or subprocess diagnostics.
		case 3:
			if size != 8 || binary.BigEndian.Uint32(payload[:4]) != 0 || payload[4] != 0 {
				return nil, errors.New("private FastCGI request failed")
			}
			_, body, ok := bytes.Cut(output.Bytes(), []byte("\r\n\r\n"))
			if !ok || len(body) > 512 {
				return nil, errors.New("invalid private check result")
			}
			return body, nil
		default:
			return nil, errors.New("unexpected private FastCGI response")
		}
	}
}
