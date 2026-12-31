package main

import (
	"context"
	"strings"
	"testing"
)

func TestBackupConnectionFTPConfigIsReadOnly(t *testing.T) {
	for _, protocol := range []string{"ftp", "ftps"} {
		destination := BackupDestination{Protocol: protocol, Host: "backup.example.test", Port: 990, Username: "backup", RemotePath: "/backup folder"}
		config, err := backupConnectionCurlConfig(destination, `secret"with\escapes`)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{"list-only\n", "max-time = 35", "/backup%20folder/", `user = "backup:secret\"with\\escapes"`, `output = "/dev/null"`} {
			if !strings.Contains(config, required) {
				t.Fatalf("missing %q in %s", required, config)
			}
		}
		for _, forbidden := range []string{"upload-file", "ftp-create-dirs", "quote =", "insecure"} {
			if strings.Contains(config, forbidden) {
				t.Fatalf("unsafe test option %s", forbidden)
			}
		}
		if strings.Contains(config, "ssl-reqd") != (protocol == "ftps") {
			t.Fatal("wrong TLS requirement")
		}
	}
}

func TestBackupConnectionRejectsConfigInjection(t *testing.T) {
	destination := BackupDestination{Protocol: "ftp", Host: "example.test", Port: 21, Username: "backup", RemotePath: "/backups"}
	for _, password := range []string{"secret\nquote = DELE file", "secret\rline", "secret\x00"} {
		if _, err := backupConnectionCurlConfig(destination, password); err == nil {
			t.Fatal("accepted password control characters")
		}
	}
	destination.RemotePath = "/backups\nquote = DELE file"
	if _, err := backupConnectionCurlConfig(destination, "secret"); err == nil {
		t.Fatal("accepted path config injection")
	}
}

func TestBackupConnectionDemoDoesNotReportSuccess(t *testing.T) {
	destination := BackupDestination{Name: "fixture", Protocol: "ftp", Host: "example.test", Port: 21, Username: "backup", RemotePath: "/backups", PasswordCipher: "fixture"}
	err := (&System{demo: true}).testBackupConnection(context.Background(), destination)
	if err == nil || !strings.Contains(err.Error(), "installed server") {
		t.Fatalf("demo falsely reported a real connection: %v", err)
	}
}

func TestBackupSFTPDirectoryProbeUsesSupportedReadOnlyCommands(t *testing.T) {
	got := backupSFTPDirectoryProbe(`/backups/site "one"`)
	if got != "cd \"/backups/site \\\"one\\\"\"\npwd\n" {
		t.Fatalf("unexpected directory probe: %q", got)
	}
	for _, forbidden := range []string{"ls -d", "mkdir", "put ", "rm "} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("invalid or mutating probe: %q", got)
		}
	}
}

func TestSnapshotSFTPConnectionCreatesParentsThenVerifiesAccess(t *testing.T) {
	folder := "/existing/nested folder/daily"
	expected := "-mkdir \"/existing\"\n-mkdir \"/existing/nested folder\"\n-mkdir \"/existing/nested folder/daily\"\ncd \"/existing/nested folder/daily\"\npwd\n"
	if got := sftpConnectionProbe(folder, true); got != expected {
		t.Fatalf("unexpected batch %q", got)
	}
	if got := sftpConnectionProbe(folder, false); got != backupSFTPDirectoryProbe(folder) {
		t.Fatal("website destination test must remain read-only")
	}
	if got := sftpConnectionProbe("/", true); got != "cd \"/\"\npwd\n" {
		t.Fatalf("attempted to create root: %q", got)
	}
}

func TestSnapshotFTPConnectionCreatesMissingFoldersWithoutUploading(t *testing.T) {
	for _, protocol := range []string{"ftps", "ftp"} {
		d := BackupDestination{Protocol: protocol, Host: "storage.example.test", Port: 21, Username: "fixture", RemotePath: "/one/two words"}
		cfg, err := ftpConnectionProbe(d, "fixture", true)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"ftp-create-dirs\n", "globoff\n", "list-only\n", "/one/two%20words/"} {
			if !strings.Contains(cfg, want) {
				t.Fatalf("%s missing %s", protocol, want)
			}
		}
		if strings.Contains(cfg, "upload-file") || strings.Contains(cfg, "quote =") || strings.Contains(cfg, "ssl-reqd") != (protocol == "ftps") {
			t.Fatal("unsafe connection probe")
		}
	}
}

func TestSnapshotProbeRejectsUnsafePathsBeforeConnecting(t *testing.T) {
	d := snapshotDeleteDestination()
	for _, folder := range []string{"relative", "/a/../b", "/a/*", "/a\nrm other", "/a/[bc]", "/a/..", strings.Repeat("/a", 129)} {
		d.RemotePath = folder
		err := (&System{demo: true}).testSnapshotConnection(context.Background(), d)
		if err == nil || !strings.Contains(err.Error(), "absolute snapshot folder") {
			t.Errorf("unexpected validation for %q: %v", folder, err)
		}
	}
}
