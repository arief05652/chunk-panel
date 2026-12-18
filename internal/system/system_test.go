package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls      []string
	userExists bool
	failPrefix string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.failPrefix != "" && strings.HasPrefix(call, f.failPrefix) {
		return "", errors.New("gagal disengaja")
	}
	if name == "id" {
		if f.userExists {
			return "1001\n", nil
		}
		return "", errors.New("no such user")
	}
	return "", nil
}

func TestProvisionUserCreatesOSUserAndHome(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err != nil {
		t.Fatalf("ProvisionUser: %v", err)
	}
	home := filepath.Join(root, "alice")
	joined := strings.Join(runner.calls, "\n")
	wantUseradd := "useradd --system --create-home --home-dir " + home + " --shell /usr/sbin/nologin --user-group web_alice"
	if !strings.Contains(joined, wantUseradd) {
		t.Fatalf("useradd tidak dipanggil dengan benar:\n%s", joined)
	}
	wantInstall := "install -d -m 0750 -o web_alice -g web_alice " + home
	if !strings.Contains(joined, wantInstall) {
		t.Fatalf("install home tidak dipanggil dengan benar:\n%s", joined)
	}
}

func TestProvisionUserExistingSkipsUseradd(t *testing.T) {
	runner := &fakeRunner{userExists: true}
	m := NewManager(t.TempDir(), runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err != nil {
		t.Fatalf("ProvisionUser: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	if strings.Contains(joined, "useradd") {
		t.Fatalf("useradd tidak boleh dipanggil untuk user yang sudah ada:\n%s", joined)
	}
	if !strings.Contains(joined, "install -d -m 0750") {
		t.Fatalf("home harus tetap dipastikan:\n%s", joined)
	}
}

func TestProvisionUserPropagatesFailure(t *testing.T) {
	runner := &fakeRunner{failPrefix: "useradd"}
	m := NewManager(t.TempDir(), runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err == nil {
		t.Fatal("error useradd harus diteruskan")
	}
}

func TestApplySliceWritesFileAndReloads(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	m.unitDir = t.TempDir()

	if err := m.ApplySlice(context.Background(), "alice", 512, 150); err != nil {
		t.Fatalf("ApplySlice: %v", err)
	}

	path := filepath.Join(m.unitDir, "hosting-alice.slice")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"[Slice]", "MemoryMax=512M", "CPUQuota=150%", "TasksMax=512"} {
		if !strings.Contains(content, want) {
			t.Errorf("slice tidak memuat %q:\n%s", want, content)
		}
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "systemctl daemon-reload") {
		t.Fatalf("daemon-reload tidak dipanggil: %v", runner.calls)
	}
}
