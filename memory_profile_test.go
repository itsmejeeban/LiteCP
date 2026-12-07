package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMemoryProfileBoundaries(t *testing.T) {
	if lowMemoryMaxKiB != 2097152 {
		t.Fatal("policy must be exactly 2 GiB in KiB")
	}
	for _, tc := range []struct {
		ram  uint64
		name string
	}{{1, "Low Memory"}, {1677721, "Low Memory"}, {1992294, "Low Memory"}, {2097151, "Low Memory"}, {2097152, "Low Memory"}, {2097153, "Normal"}, {4194304, "Normal"}} {
		for _, swap := range []uint64{0, 8 * 1024 * 1024} {
			p, err := parseMemoryProfile(fmt.Sprintf("MemTotal: %d kB\nSwapTotal: %d kB\n", tc.ram, swap))
			if err != nil || p.Name != tc.name || p.PhysicalKiB != tc.ram {
				t.Fatalf("%+v swap=%d: %+v %v", tc, swap, p, err)
			}
		}
	}
}

func TestMemoryProfileMalformed(t *testing.T) {
	for _, text := range []string{"", "MemTotal: 0 kB\nSwapTotal: 0 kB", "MemTotal: -1 kB\nSwapTotal: 0 kB", "MemTotal: 2097152 MB\nSwapTotal: 0 kB", "MemTotal: 4 kB\nMemTotal: 5 kB\nSwapTotal: 0 kB", "MemTotal: 4 kB", "MemTotal: 18446744073709551616 kB\nSwapTotal: 0 kB", "MemTotal: 1.5 kB\nSwapTotal: 0 kB", "MemTotal: 4 kB junk\nSwapTotal: 0 kB"} {
		if _, err := parseMemoryProfile(text); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
}

func TestMemoryPoolTuningPreservedAndRepeatable(t *testing.T) {
	existing := "[site]\npm = dynamic\npm.max_children = 11\npm.start_servers = 2\npm.min_spare_servers = 1\npm.max_spare_servers = 3\n"
	desired := "[site]\npm = ondemand\npm.max_children = 2\nphp_admin_value[memory_limit] = 512M\n"
	got := preservePoolTuning(existing, desired)
	for _, line := range []string{"pm = dynamic", "pm.max_children = 11", "pm.start_servers = 2", "php_admin_value[memory_limit] = 512M"} {
		if !strings.Contains(got, line) {
			t.Fatal(got)
		}
	}
	if again := preservePoolTuning(got, desired); again != got {
		t.Fatalf("repeat changed tuning:\n%s\n%s", got, again)
	}
}

func memoryTestShell(t *testing.T) string {
	t.Helper()
	if shell := os.Getenv("LITECP_TEST_SHELL"); shell != "" {
		return shell
	}
	shell, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash not available; set LITECP_TEST_SHELL to run installer fixtures")
	}
	return shell
}

func runMemoryShell(t *testing.T, meminfo, commands string) (string, error) {
	t.Helper()
	shell := memoryTestShell(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "meminfo")
	if meminfo != "<missing>" {
		if err := os.WriteFile(input, []byte(meminfo), 0600); err != nil {
			t.Fatal(err)
		}
	}
	helper, _ := filepath.Abs("scripts/prepare-low-memory.sh")
	template, _ := filepath.Abs("deploy/fpm-ubuntu.conf")
	ini, _ := filepath.Abs("deploy/php-litecp.ini")
	prefix := ""
	if runtime.GOOS == "windows" {
		prefix = "chmod() { :; }; "
	} // MSYS bundle lacks chmod; permission validation requires Linux.
	cmd := exec.Command(shell, "-c", prefix+`source "$1"; LITECP_MEMORY_REPORT_ONLY=1; export LITECP_MEMINFO_PATH="$2"; litecp_memory_prepare; `+commands, "memory-test", filepath.ToSlash(helper), filepath.ToSlash(input), filepath.ToSlash(dir), filepath.ToSlash(template), filepath.ToSlash(ini))
	cmd.Env = append(os.Environ(), "LITECP_SWAP_MODE=skip", "GOFLAGS=", "PATH="+filepath.Dir(shell)+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func TestMemoryInstallerProfilesAndPreservation(t *testing.T) {
	for _, tc := range []struct {
		ram                        uint64
		profile, children, opcache string
	}{{1677721, "low", "1", "32"}, {2097152, "low", "1", "32"}, {2097153, "normal", "10", "128"}} {
		text := fmt.Sprintf("MemTotal: %d kB\nSwapTotal: 0 kB\n", tc.ram)
		output, err := runMemoryShell(t, text, `
 litecp_memory_prepare
 [[ $LITECP_MEMORY_PROFILE == `+tc.profile+` ]]
 litecp_memory_php_pool "$4" /test.sock "$3/pool.conf"
 litecp_memory_php_ini "$5" "$3/php.ini"
 grep -q '^pm.max_children = `+tc.children+`$' "$3/pool.conf"
 grep -q '^opcache.memory_consumption = `+tc.opcache+`$' "$3/php.ini"
 cp "$3/pool.conf" "$3/before"
 litecp_memory_php_pool "$4" /different.sock "$3/pool.conf"
 cmp "$3/before" "$3/pool.conf"
 printf 'administrator tuning\n' > "$3/php.ini"
 litecp_memory_php_ini "$5" "$3/php.ini"
 grep -qx 'administrator tuning' "$3/php.ini"
 litecp_memory_database_config "$3/mysql.cnf" almalinux 1
 cp "$3/mysql.cnf" "$3/mysql-before"
 litecp_memory_database_config "$3/mysql.cnf" almalinux 1
 cmp "$3/mysql-before" "$3/mysql.cnf"
 if [[ $LITECP_MEMORY_PROFILE == low ]]; then grep -qx 'innodb_buffer_pool_size=128M' "$3/mysql.cnf"; else ! grep -q 'innodb_buffer_pool_size' "$3/mysql.cnf"; fi
 litecp_memory_database_config "$3/mysql-existing-install.cnf" ubuntu 0
 ! grep -q 'innodb_buffer_pool_size' "$3/mysql-existing-install.cnf"
 LITECP_MEMORY_TUNING_PROFILE=normal litecp_memory_php_pool "$4" /existing.sock "$3/existing-install-pool.conf"
 grep -qx 'pm.max_children = 10' "$3/existing-install-pool.conf"
 [[ $GOFLAGS != *'-p=1 -p=1'* ]]
 `)
		if err != nil {
			t.Fatalf("RAM %d: %v\n%s", tc.ram, err, output)
		}
	}
}

func TestMemoryInstallerRejectsMalformed(t *testing.T) {
	for _, text := range []string{"<missing>", "", "MemTotal: 0 kB\nSwapTotal: 0 kB", "MemTotal: 5 MB\nSwapTotal: 0 kB", "MemTotal: 5 kB\nMemTotal: 6 kB\nSwapTotal: 0 kB", "MemTotal: 18446744073709551616 kB\nSwapTotal: 0 kB"} {
		output, err := runMemoryShell(t, text, "echo UNEXPECTED_SUCCESS")
		if err == nil || strings.Contains(output, "UNEXPECTED_SUCCESS") {
			t.Fatalf("accepted malformed input %q: %s", text, output)
		}
	}
}

func TestMemoryAdmissionPolicy(t *testing.T) {
	for _, name := range []string{"Low Memory", "Normal", "Unknown"} {
		calls := 0
		release, err := admitMemoryJob(context.Background(), MemoryProfile{Name: name}, func() (func(), error) { calls++; return func() {}, nil })
		if err != nil {
			t.Fatal(err)
		}
		release()
		expected := 1
		if name == "Normal" {
			expected = 0
		}
		if calls != expected {
			t.Fatalf("%s: %d admissions", name, calls)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := admitMemoryJob(ctx, MemoryProfile{Name: "Normal"}, func() (func(), error) { t.Fatal("cancelled admission"); return nil, nil }); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestMemoryHeadroomWarningAndSwapDetection(t *testing.T) {
	p, err := parseMemoryProfile("MemTotal: 4194304 kB\nSwapTotal: 2097152 kB\nMemAvailable: 131072 kB\n")
	if err != nil || p.Name != "Normal" || p.SwapKiB != 2097152 || !strings.Contains(p.Warning, "512 MiB") {
		t.Fatalf("%+v %v", p, err)
	}
	output, err := runMemoryShell(t, "MemTotal: 2097152 kB\nSwapTotal: 4194304 kB\n", `[[ $LITECP_MEMORY_PROFILE == low && $LITECP_BUILD_JOBS == 1 ]]`)
	if err != nil || strings.Contains(output, "No active swap") {
		t.Fatalf("%v %s", err, output)
	}
}

func TestMemoryPreservesImplicitPoolMemoryLimit(t *testing.T) {
	existing := "[site]\nphp_admin_value[memory_limit] = 384M\n"
	desired := "[site]\nphp_admin_value[memory_limit] = 128M\n"
	got := preserveFPMDirective(existing, desired, "php_admin_value[memory_limit]")
	if strings.Count(got, "memory_limit") != 1 || !strings.Contains(got, "384M") {
		t.Fatal(got)
	}
	if preserveFPMDirective(existing, got, "php_admin_value[memory_limit]") != got {
		t.Fatal("not repeatable")
	}
}

func TestMemoryNestedOperationReusesAdmission(t *testing.T) {
	ctx := context.WithValue(context.Background(), memoryJobContextKey{}, true)
	next, release, err := enterMemoryJob(ctx)
	if err != nil || next != ctx {
		t.Fatal(err)
	}
	release()
}
