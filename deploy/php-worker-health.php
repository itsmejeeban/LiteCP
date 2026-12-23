<?php
// This script is installed in a root-owned private directory. LiteCP calls
// it directly over the website's Unix FastCGI socket.
if ((get_included_files()[0] ?? '') !== __FILE__ ||
    ($_SERVER['LITECP_PRIVATE_CHECK'] ?? '') !== '1' ||
    ($_SERVER['SCRIPT_FILENAME'] ?? '') !== __FILE__) {
    http_response_code(404);
    exit;
}
header('Content-Type: application/json');
@ini_set('display_errors', '0');

function checkResult($status) {
    echo json_encode(['status' => $status]);
    exit;
}

if (PHP_VERSION_ID < 70400 || !function_exists('proc_open') ||
    !function_exists('proc_get_status') || !function_exists('proc_terminate') ||
    !function_exists('proc_close')) {
    checkResult('policy_denied');
}
$check = json_decode(file_get_contents('php://input', false, null, 0, 20000), true);
if (!is_array($check)) {
    checkResult('startup_failed');
}
if (!function_exists('posix_geteuid') || !function_exists('posix_getegid') ||
    posix_geteuid() !== $check['workerUid'] || posix_getegid() !== $check['workerGid'] ||
    PHP_MAJOR_VERSION . '.' . PHP_MINOR_VERSION !== $check['workerPhp']) {
    checkResult('policy_denied');
}
$target = $check['executable'];
if (@realpath($target) !== $target || !@is_file($target) ||
    !@is_readable($target) || !@is_executable($target)) {
    checkResult('executable_unavailable');
}
if (!function_exists('hash_file') || @hash_file('sha256', $target) !== $check['executableHash']) {
    checkResult('policy_denied');
}
$seconds = $check['timeoutSeconds'];
if (!is_int($seconds) || $seconds < 1 || $seconds > 10) {
    checkResult('policy_denied');
}
if (!@function_exists('stream_select')) {
    checkResult('policy_denied');
}
// Further restrict native executables with a read-only site mount. PHP's
// open_basedir does not apply once an external process has started.
$home = $check['home'];
$command = array_merge([
    '/usr/bin/timeout', '--kill-after=1s', (string) $seconds . 's',
    '/usr/bin/bwrap', '--die-with-parent', '--unshare-user', '--unshare-all',
    '--cap-drop', 'ALL', '--info-fd', '3', '--ro-bind', '/usr', '/usr',
    '--ro-bind-try', '/bin', '/bin', '--ro-bind-try', '/lib', '/lib',
    '--ro-bind-try', '/lib64', '/lib64', '--ro-bind-try', '/etc/ld.so.cache', '/etc/ld.so.cache',
    '--dev', '/dev', '--proc', '/proc', '--tmpfs', '/tmp', '--ro-bind', $home, $home,
    '--chdir', dirname($target), '--', $target
], $check['arguments']);
$process = @proc_open($command, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w'], 3 => ['pipe', 'w']],
    $pipes, dirname($target), null, ['bypass_shell' => true]);
if (!is_resource($process)) {
    checkResult('startup_failed');
}
$input = $check['input'];
foreach ($pipes as $pipe) {
    stream_set_blocking($pipe, false);
}
$stdout = '';
$bytes = 0;
$end = microtime(true) + $seconds + 1.5;
$result = null;
$sandboxReady = false;
do {
    if (is_resource($pipes[0]) && $input === '') {
        fclose($pipes[0]);
    }
    $read = array_values(array_filter([$pipes[1], $pipes[2], $pipes[3]], function ($pipe) { return !feof($pipe); }));
    $write = is_resource($pipes[0]) ? [$pipes[0]] : [];
    $except = null;
    if ($read || $write) {
        if (@stream_select($read, $write, $except, 0, 50000) === false) {
            $result = 'startup_failed';
            break;
        }
        foreach ($write as $pipe) {
            $written = @fwrite($pipe, $input);
            if ($written === false) {
                fclose($pipe);
            } elseif ($written > 0) {
                $input = substr($input, $written);
            }
        }
        foreach ($read as $pipe) {
            $chunk = @fread($pipe, 4096);
            if ($chunk === false) {
                $result = 'startup_failed';
                break 2;
            }
            if ($pipe === $pipes[3] && $chunk !== '') {
                $sandboxReady = true;
            }
            $bytes += strlen($chunk);
            if ($bytes > 16384) {
                $result = 'output_limit';
                break 2;
            }
            if ($pipe === $pipes[1] && $check['expectedHash'] !== '') {
                $stdout .= $chunk;
            }
        }
    } else {
        usleep(10000);
    }
    $state = proc_get_status($process);
    if (!$state['running'] && !isset($exitCode)) {
        $exitCode = $state['exitcode'];
    }
    if (isset($exitCode) && feof($pipes[1]) && feof($pipes[2]) && feof($pipes[3])) {
        break;
    }
} while (microtime(true) < $end);
if ($result !== null || !isset($exitCode) || !feof($pipes[1]) || !feof($pipes[2]) || !feof($pipes[3])) {
    // Closing the pipes stops any producer blocked on output.
    @proc_terminate($process);
    $result = $result ?? 'timeout';
}
foreach ($pipes as $pipe) {
    if (is_resource($pipe)) {
        fclose($pipe);
    }
}
@proc_close($process);
if ($result !== null) {
    checkResult($result);
}
if ($exitCode === 124 || $exitCode === 137) {
    checkResult('timeout');
}
if (!$sandboxReady) {
    checkResult('policy_denied');
}
if (in_array($exitCode, [-1, 125, 126, 127], true)) {
    checkResult('startup_failed');
}
if ($exitCode !== $check['expectedExitCode'] ||
    ($check['expectedHash'] !== '' && hash('sha256', $stdout) !== $check['expectedHash'])) {
    checkResult('unexpected_response');
}
checkResult('passed');
