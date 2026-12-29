# Sign in to LiteCP from a PHP app

An approved PHP backend can launch a browser sign-in to the primary LiteCP panel owner’s account. LiteCP asks for a six-digit authenticator code on every launch when owner two-factor authentication (2FA) is enabled. The browser opens the dashboard directly when 2FA is off.

Use LiteCP 8.0.21 or later. The `sso.admin_login` permission appears under **API → API Rule**. Existing WHMCS installations can keep using their [WHMCS action and launch URL](whmcs-server-module.md).

## Create a credential

1. Sign in to LiteCP as the primary owner. In **API → API Rule**, create or edit a custom SSO rule. Select `sso.admin_login` individually and add any other available actions the app needs. For example, select `panel.system_snapshots.settings.get` to read snapshot settings without granting restore access.
2. In **API → API Credential**, assign the SSO rule and any additional rules to the app's credential. In **Allowed IP addresses / CIDRs**, enter the PHP server's outbound IP as LiteCP sees it. Use a single host address when possible, such as `203.0.113.10/32` or `2001:db8::10/128`. LiteCP requires a source IP restriction for the entire custom SSO credential and rejects unrestricted ranges.
3. Save the identifier and the one-time secret in your PHP app's server-side configuration. Set the panel origin to a fixed HTTPS address with a certificate the app can verify, such as `https://litecp.example.test:4321`.

**Permissions apply immediately to every credential using the rule.** Browser sign-in still requires the owner's authenticator code when enabled. Other granted API actions run directly with the credential, without a browser prompt. Give each app its own credential and grant only the actions it needs. To add SSO to an existing integration, assign a separate SSO rule to the credential. LiteCP blocks converting an already assigned ordinary rule into a custom SSO rule.

To add snapshot access to an existing custom SSO rule, select **API → API Rule → Edit** and search for `snapshot`. Select `panel.system_snapshots.get` for listing, status and downloads, and `panel.system_snapshots.post` for creation. Leave restore unchecked unless required. Clear the search to review all selections, then select **Save rule**. A credential that already uses this rule keeps its identifier and secret.

Combining custom SSO with any available action or assigning multiple rules to the same SSO credential requires LiteCP 9.0.5 or later. Versions through 9.0.4 support only one rule per custom SSO credential. On those versions the only additional permission supported in that rule is Dashboard metrics, available since 8.0.23.

To rotate a credential, create and test a replacement, update the app, then revoke the old one under **API → API Credential**. Select **Revoke** to block future issuance and completion of pending sign-ins. Established panel sessions follow the normal LiteCP session policy. [External API credentials](panel-api.md)

## Request a sign-in ticket

From the authorized PHP backend, send `POST https://PANEL:PORT/api/v1` as JSON. Use an empty object for `parameters`.

```http
POST /api/v1 HTTP/1.1
Host: litecp.example.test:4321
Content-Type: application/json
X-LiteCP-Identifier: <API_IDENTIFIER>
X-LiteCP-Secret: <REDACTED_API_SECRET>

{"action":"sso.admin_login","parameters":{}}
```

Set `LITECP_PANEL_ORIGIN`, `LITECP_SSO_IDENTIFIER`, and `LITECP_SSO_SECRET` in the server shell to test the request with cURL. The command keeps the credential headers out of cURL's command-line arguments.

```sh
response=$(
  printf 'X-LiteCP-Identifier: %s\nX-LiteCP-Secret: %s\n' \
    "$LITECP_SSO_IDENTIFIER" "$LITECP_SSO_SECRET" |
  curl --silent --show-error --fail --max-time 10 --proto '=https' \
    --header @- \
    --header 'Content-Type: application/json' \
    --data-binary '{"action":"sso.admin_login","parameters":{}}' \
    "${LITECP_PANEL_ORIGIN%/}/api/v1"
)
```

On success, LiteCP returns HTTP 200.

```json
{"ticket":"<REDACTED_TICKET>","expiresIn":60}
```

The response contains a live, single-use ticket. Treat it as a secret and keep it out of logs and shell traces. In a shell test, run `unset response` when finished.

| HTTP status | Meaning |
| --- | --- |
| 400 | The request body is invalid. Check the JSON and use empty parameters without extra fields. |
| 401 | The credential is invalid, disabled, expired, or revoked, or the request came from an unapproved source IP. |
| 403 | The credential lacks permission, fails the dedicated SSO credential requirements, or the request did not use HTTPS. |
| 429 | The API or sign-in request limit was reached. Follow the server's `Retry-After` header when present. |

Errors use a JSON object with an `error` string. Show a short error to the app user and keep credential and ticket values out of incident logs.

## Open the panel in the browser

Redirect the browser to the configured HTTPS origin and the fixed LiteCP landing path, with the ticket as the fragment.

```text
https://litecp.example.test:4321/api/sso#<REDACTED_TICKET>
```

The ticket expires after 60 seconds. The LiteCP page removes it from the address bar, then redeems it on the same origin. With owner 2FA enabled, LiteCP asks the user for a six-digit authenticator code on the panel before creating a new session, even if the browser already has a session. The challenge lasts up to five minutes and allows five incorrect attempts. When the challenge expires or its attempts run out, open a fresh sign-in from the PHP app. Use the regular LiteCP sign-in page if you need a recovery code. If the owner has 2FA off, LiteCP opens the dashboard after accepting the ticket.

Your PHP app authorizes the launch and redirects the browser. LiteCP receives and verifies the authenticator code and creates the panel session.

LiteCP's own landing page handles these same-origin browser responses.

| HTTP status | JSON | Browser result |
| --- | --- | --- |
| 200 | `{"ok":true}` | LiteCP sets the panel session and opens the dashboard. |
| 202 | `{"twoFactorRequired":true,"challenge":"<REDACTED_CHALLENGE>"}` | LiteCP sets a temporary browser cookie and opens the authenticator prompt. |
| 401 | `{"twoFactorRequired":true,"error":"<MESSAGE>"}` | The authenticator code was rejected. The user can retry within the challenge limit. |

Other 401 responses indicate an expired or unauthorized sign-in and require a fresh launch from the app. A 429 response means the user should wait and try again.

## PHP application example

Download [`litecp-sso-launch.php`](../examples/php/litecp-sso-launch.php) and place it behind the authenticated routes of your app. It uses PHP with the cURL extension and expects the server environment variables shown in the cURL example. The browser should submit to this handler only after your app verifies the current user's permission to open LiteCP. Apply your app's authentication and authorization to both the page that displays the button and the POST handler. Use the same session configuration for both routes.

On the protected page, after your app checks that permission, prepare the session and render a POST form.

```php
<?php
if (session_status() !== PHP_SESSION_ACTIVE) {
    session_start();
}
$_SESSION['litecp_launch_allowed'] = true;
$_SESSION['litecp_launch_csrf'] = bin2hex(random_bytes(32));
?>
<form method="post" action="/litecp-sso-launch.php">
  <input type="hidden" name="csrf_token"
         value="<?= htmlspecialchars($_SESSION['litecp_launch_csrf'], ENT_QUOTES, 'UTF-8') ?>">
  <button type="submit">Open LiteCP</button>
</form>
```

The handler checks the form token, requests a ticket via HTTPS, and returns a redirect to LiteCP. Adapt the route and session checks to your framework as needed. Keep the API credential in the backend and keep the raw API response, redirect header, and authenticator codes out of logs.
