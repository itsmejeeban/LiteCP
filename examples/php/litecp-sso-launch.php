<?php
declare(strict_types=1);

// Mount this POST handler inside your authenticated PHP app. Your app must set
// the session values shown in docs/sso-integration.md after verifying its own
// user's current permission. Load your app's session configuration first if
// it differs from PHP's default.
function denyLitecpLaunch(int $status, string $message): void
{
    http_response_code($status);
    header('Content-Type: text/plain; charset=UTF-8');
    exit($message);
}

header('Cache-Control: no-store');
header('Referrer-Policy: no-referrer');

if (($_SERVER['REQUEST_METHOD'] ?? '') !== 'POST') {
    header('Allow: POST');
    denyLitecpLaunch(405, 'Use the Open LiteCP button in your application.');
}
if (session_status() !== PHP_SESSION_ACTIVE && !session_start()) {
    denyLitecpLaunch(500, 'The application could not open your session.');
}

$expectedToken = $_SESSION['litecp_launch_csrf'] ?? null;
$submittedToken = $_POST['csrf_token'] ?? null;
$allowed = ($_SESSION['litecp_launch_allowed'] ?? false) === true;
if (!$allowed || !is_string($expectedToken) || $expectedToken === ''
    || !is_string($submittedToken) || !hash_equals($expectedToken, $submittedToken)
) {
    denyLitecpLaunch(403, 'Your application did not authorize this sign-in request.');
}
// Require the app to verify permission again before rendering another button.
unset($_SESSION['litecp_launch_allowed'], $_SESSION['litecp_launch_csrf']);
session_write_close();

$panelOrigin = rtrim((string) getenv('LITECP_PANEL_ORIGIN'), '/');
$identifier = (string) getenv('LITECP_SSO_IDENTIFIER');
$secret = (string) getenv('LITECP_SSO_SECRET');

// Only server configuration supplies the API and browser destination.
$originParts = parse_url($panelOrigin);
if (filter_var($panelOrigin, FILTER_VALIDATE_URL) === false
    || !is_array($originParts)
    || ($originParts['scheme'] ?? '') !== 'https'
    || ($originParts['host'] ?? '') === ''
    || isset($originParts['path']) || isset($originParts['user'])
    || isset($originParts['pass']) || isset($originParts['query']) || isset($originParts['fragment'])
    || $identifier === '' || $secret === '' || strpbrk($identifier . $secret, "\r\n") !== false
) {
    denyLitecpLaunch(500, 'Configure the LiteCP HTTPS origin and SSO credential on the server.');
}
if (!function_exists('curl_init')) {
    denyLitecpLaunch(500, 'Enable the PHP cURL extension on the application server.');
}

$request = curl_init($panelOrigin . '/api/v1');
if ($request === false) {
    denyLitecpLaunch(502, 'Could not initialize the LiteCP request.');
}
$configured = curl_setopt_array($request, [
    CURLOPT_POST => true,
    CURLOPT_RETURNTRANSFER => true,
    CURLOPT_FOLLOWLOCATION => false,
    CURLOPT_SSL_VERIFYPEER => true,
    CURLOPT_SSL_VERIFYHOST => 2,
    CURLOPT_CONNECTTIMEOUT => 5,
    CURLOPT_TIMEOUT => 10,
    CURLOPT_HTTPHEADER => [
        'Content-Type: application/json',
        'X-LiteCP-Identifier: ' . $identifier,
        'X-LiteCP-Secret: ' . $secret,
    ],
    CURLOPT_POSTFIELDS => '{"action":"sso.admin_login","parameters":{}}',
]);
if (!$configured) {
    denyLitecpLaunch(502, 'Could not configure the LiteCP HTTPS request.');
}
$response = curl_exec($request);
$status = (int) curl_getinfo($request, CURLINFO_RESPONSE_CODE);
unset($request);

if ($response === false) {
    denyLitecpLaunch(502, 'Could not reach LiteCP over verified HTTPS.');
}
if ($status === 401 || $status === 403) {
    denyLitecpLaunch(502, 'LiteCP rejected the integration credential or permission.');
}
if ($status === 429) {
    denyLitecpLaunch(503, 'LiteCP is limiting sign-in requests. Try again shortly.');
}
if ($status !== 200) {
    denyLitecpLaunch(502, 'LiteCP could not start sign-in.');
}

$result = json_decode($response, true);
$ticket = is_array($result) ? ($result['ticket'] ?? null) : null;
if (!is_string($ticket) || preg_match('/\A[A-Za-z0-9_-]{40,128}\z/', $ticket) !== 1) {
    denyLitecpLaunch(502, 'LiteCP returned an invalid sign-in ticket.');
}

// The response body and redirect contain a live ticket. Keep them out of logs.
header('Location: ' . $panelOrigin . '/api/sso#' . $ticket, true, 303);
exit;
