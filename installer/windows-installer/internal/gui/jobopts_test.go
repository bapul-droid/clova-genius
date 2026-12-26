package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clova-xiaozhi-installer/internal/landiscover"
	"clova-xiaozhi-installer/internal/orchestrator"
)

func TestGUIToBackendBackupDirPropagationAllModes(t *testing.T) {
	base := t.TempDir()
	custom := filepath.Join(base, "Clova-2", "clova-full-backup-20261215-120052")

	for _, mode := range []orchestrator.OperationMode{
		orchestrator.ModeFreshInstall,
		orchestrator.ModeRestoreBackup,
		orchestrator.ModeUpdateKeepConfig,
		orchestrator.ModeConfigureOnly,
		orchestrator.ModeSSHAccess,
		orchestrator.ModeBackupOnly,
		orchestrator.ModeTestRAMBootOnly,
	} {
		opts := BuildJobOptions(FormInputs{
			Mode:           mode,
			BaseDir:        base,
			BackupDirInput: "  " + custom + "  ",
			WiFiSSID:       "Home24G",
		})
		if opts.BackupDir != custom || opts.RestoreBackupDir != custom {
			t.Fatalf("mode %d: BackupDir=%q RestoreBackupDir=%q want %q", mode, opts.BackupDir, opts.RestoreBackupDir, custom)
		}
		dirs := orchestrator.HistoricalBackupDirs(opts)
		if len(dirs) != 1 || dirs[0] != custom {
			t.Fatalf("mode %d: HistoricalBackupDirs=%v want [%s] (must NEVER be empty on FreshInstall or Restore)", mode, dirs, custom)
		}
	}

	// Empty GUI input falls back to <base>/backups.
	opts := BuildJobOptions(FormInputs{Mode: orchestrator.ModeFreshInstall, BaseDir: base})
	wantDefault := filepath.Join(base, "backups")
	if opts.BackupDir != wantDefault {
		t.Fatalf("default BackupDir=%q want %q", opts.BackupDir, wantDefault)
	}
}

func TestSessionLANTargetNeverPicksWrongClova(t *testing.T) {
	clova1 := landiscover.DiscoveredHost{IP: "192.168.10.20", MAC: "c0:84:7d:00:00:01", SSHOpen: true}
	clova2 := landiscover.DiscoveredHost{IP: "192.168.10.21", MAC: "d4:12:43:00:00:02", SSHOpen: true}

	// Case 1: Active USB session for Clova Unit B, Clova Unit B not yet on Wi-Fi, only Clova Unit A on LAN.
	// Must NOT pick Clova Unit A even though last-device.json might remember Clova Unit A!
	usbTarget := SessionLANTarget{Active: true, MAC: clova2.MAC}
	got, why, ok := usbTarget.ResolveLANHost([]landiscover.DiscoveredHost{clova1}, clova1.MAC)
	if ok || got.IP != "" || !strings.Contains(why, "menunggu perangkat target") {
		t.Fatalf("USB target Clova Unit B must not pick Clova Unit A: got=%+v ok=%v why=%q", got, ok, why)
	}

	// Case 2: Active USB session whose real Wi-Fi MAC is not yet known (e.g. stock Naver).
	// Must NOT fall back to last-device.json (Clova Unit A) and must NOT pick lone Clova Unit A.
	usbUnknown := SessionLANTarget{Active: true, MAC: ""}
	got, why, ok = usbUnknown.ResolveLANHost([]landiscover.DiscoveredHost{clova1}, clova1.MAC)
	if ok || got.IP != "" || !strings.Contains(why, "BELUM DIVERIFIKASI") {
		t.Fatalf("USB session with unknown MAC must not pick Clova Unit A: got=%+v ok=%v why=%q", got, ok, why)
	}

	// Case 3: Clova Unit B comes online after reboot -> exact MAC match wins over Clova Unit A.
	got, _, ok = usbTarget.ResolveLANHost([]landiscover.DiscoveredHost{clova1, clova2}, clova1.MAC)
	if !ok || got.IP != clova2.IP {
		t.Fatalf("expected Clova Unit B %s once online, got %+v ok=%v", clova2.IP, got, ok)
	}

	// Case 4: No USB session active (general LAN detection) with no remembered MAC and 1 host -> OK.
	noUSB := SessionLANTarget{Active: false}
	got, _, ok = noUSB.ResolveLANHost([]landiscover.DiscoveredHost{clova1}, "")
	if !ok || got.IP != clova1.IP {
		t.Fatalf("general LAN detection should allow lone Clova when no USB session is active: got=%+v ok=%v", got, ok)
	}
}


func TestSessionLANTargetEffectiveTargetMAC(t *testing.T) {
	if got := (SessionLANTarget{Active: true, MAC: "2A-3B-4C-5D-6E-7F"}).EffectiveTargetMAC("c0:84:7d:00:00:01"); got != "2a:3b:4c:5d:6e:7f" {
		t.Fatalf("active USB target MAC must win over remembered MAC: got %q", got)
	}
	if got := (SessionLANTarget{Active: true, MAC: ""}).EffectiveTargetMAC("c0:84:7d:00:00:01"); got != "" {
		t.Fatalf("active USB session with unknown MAC must NOT leak stale remembered MAC: got %q", got)
	}
	if got := (SessionLANTarget{Active: false}).EffectiveTargetMAC("D4-12-43-00-00-02"); got != "d4:12:43:00:00:02" {
		t.Fatalf("inactive USB session should use normalized remembered MAC: got %q", got)
	}
	if got := (SessionLANTarget{Active: false}).EffectiveTargetMAC(""); got != "" {
		t.Fatalf("empty remembered MAC should stay empty: got %q", got)
	}
}

func TestBuildJobOptionsSeparatesRestoreAndParentBackupDir(t *testing.T) {
	opts := BuildJobOptions(FormInputs{
		BaseDir:               "/tmp/pkg",
		BackupDirInput:        "/backups/parent",
		RestoreBackupDirInput: "/backups/parent/clova-checkpoint-20261222-124603",
	})
	if opts.BackupDir != "/backups/parent" {
		t.Fatalf("BackupDir should remain parent folder, got %q", opts.BackupDir)
	}
	if opts.RestoreBackupDir != "/backups/parent/clova-checkpoint-20261222-124603" {
		t.Fatalf("RestoreBackupDir should use selected backup path, got %q", opts.RestoreBackupDir)
	}
	fallback := BuildJobOptions(FormInputs{
		BaseDir:        "/tmp/pkg",
		BackupDirInput: "/backups/parent",
	})
	if fallback.RestoreBackupDir != "/backups/parent" {
		t.Fatalf("RestoreBackupDir should fallback to BackupDir when empty, got %q", fallback.RestoreBackupDir)
	}
}

func TestResolveInitialBackupDir(t *testing.T) {
	freshPkg := t.TempDir()
	remembered := t.TempDir()

	// Fresh package without local backups/ restores the operator's last existing backup root.
	if got := ResolveInitialBackupDir(freshPkg, remembered); got != filepath.Clean(remembered) {
		t.Fatalf("expected remembered backup root %q, got %q", remembered, got)
	}
	// Nonexistent remembered folder falls back cleanly to <baseDir>/backups.
	if got := ResolveInitialBackupDir(freshPkg, filepath.Join(freshPkg, "missing")); got != filepath.Join(freshPkg, "backups") {
		t.Fatalf("expected default backups dir, got %q", got)
	}
	// Once local <baseDir>/backups is non-empty, it takes precedence.
	localBak := filepath.Join(freshPkg, "backups")
	if err := os.MkdirAll(filepath.Join(localBak, "clova-full-backup-20261225-183037"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveInitialBackupDir(freshPkg, remembered); got != localBak {
		t.Fatalf("expected non-empty local backups %q, got %q", localBak, got)
	}
}
