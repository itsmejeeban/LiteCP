# WHMCS server integration

The LiteCP WHMCS server module targets WHMCS 8.9.0 and uses the existing HTTPS API credential envelope. WHMCS server information and administrator SSO were introduced in LiteCP 6.0.55.

| Action | Parameters | Response |
|---|---|---|
| `whmcs.server_info` | Empty object | `version` string, `websiteCount` integer, `loadAverages` array of three numbers or null when unavailable |
| `whmcs.admin_sso` | Empty object | `ticket` string, `expiresIn: 60` |

Grant both permissions explicitly to a dedicated credential. Restrict the credential to the WHMCS server's outbound IP. The panel owner must sign in to LiteCP and enable **Trust WHMCS administrator SSO** on the API page. This setting is disabled by default. If the module only needs inventory, grant `whmcs.server_info` by itself.

The module puts the ticket in the fragment of `https://PANEL:PORT/api/whmcs/sso#TICKET`. LiteCP removes the fragment and redeems the ticket using a same-origin JSON POST. The ticket is single-use and expires after 60 seconds. The module can keep its existing API request and launch URL.

Starting in LiteCP 8.0.21, when owner two-factor authentication (2FA) is enabled, every launch asks for a six-digit LiteCP authenticator code, including in a browser already signed in to the panel. The challenge lasts up to five minutes and allows five incorrect attempts. The owner can use a recovery code through the regular LiteCP sign-in page. When owner 2FA is off, the launch opens the dashboard directly.

LiteCP checks the credential, source IP restriction, SSO permission, and WHMCS trust setting before completing sign-in. The source IP restriction applies to the WHMCS server. Disabling trust or revoking the credential blocks new and pending logins. Established sessions follow the normal LiteCP session policy. Keep credential headers, tickets, codes, and the launch URL fragment out of logs.

For custom PHP applications, see [Sign in to LiteCP from a PHP app](sso-integration.md).
