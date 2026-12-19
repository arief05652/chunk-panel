package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	nodeInstallVersionRe   = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
	pythonInstallVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)
)

// ValidateRuntimeInstall memvalidasi runtime dan versi dari form admin.
func ValidateRuntimeInstall(runtime, version string) error {
	return validateInstallVersion(runtime, version)
}

func validateInstallVersion(runtime, version string) error {
	switch runtime {
	case "node":
		if !nodeInstallVersionRe.MatchString(version) {
			return fmt.Errorf("versi Node.js tidak valid: %q (contoh: 22 atau 22.12.0)", version)
		}
	case "python":
		if !pythonInstallVersionRe.MatchString(version) {
			return fmt.Errorf("versi Python tidak valid: %q (contoh: 3.13 atau 3.13.1)", version)
		}
	default:
		return fmt.Errorf("runtime tidak dikenal: %q", runtime)
	}
	return nil
}

// RuntimeToolVersions mengembalikan versi uv dan nvm yang terpasang.
func (m *Manager) RuntimeToolVersions(ctx context.Context) (uvVersion, nvmVersion string) {
	if out, err := m.runner.Run(ctx, m.uvBinary, "--version"); err == nil {
		fields := strings.Fields(strings.TrimSpace(out))
		if len(fields) >= 2 {
			uvVersion = strings.TrimPrefix(fields[1], "v")
		} else if len(fields) == 1 {
			uvVersion = strings.TrimPrefix(fields[0], "v")
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.nvmDir, "package.json")); err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			nvmVersion = strings.TrimSpace(pkg.Version)
		}
	}
	return uvVersion, nvmVersion
}

func (m *Manager) refreshNodeSymlinks(ctx context.Context) error {
	binDirs := discoverNodeBinDirsIn(m.nvmDir)
	if len(binDirs) == 0 {
		return nil
	}
	versions := make([]string, 0, len(binDirs))
	for version := range binDirs {
		versions = append(versions, version)
	}
	sortedVersionsDesc(versions)
	preferred := versions[0]
	if _, ok := binDirs[m.defaultNodeMajor]; ok && m.defaultNodeMajor != "" {
		preferred = m.defaultNodeMajor
	}
	binDir := binDirs[preferred]
	for _, name := range []string{"node", "npm", "npx"} {
		source := filepath.Join(binDir, name)
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if _, err := m.runner.Run(ctx, "ln", "-sfn", source, filepath.Join("/usr/local/bin", name)); err != nil {
			return fmt.Errorf("symlink %s: %w", name, err)
		}
	}
	exact := strings.TrimPrefix(filepath.Base(filepath.Dir(binDir)), "v")
	script := `set -eu; . "$NVM_DIR/nvm.sh" --no-use; nvm alias default "$1" >/dev/null`
	if _, err := m.runner.Run(ctx, "env", "NVM_DIR="+m.nvmDir, "bash", "-c", script, "_", exact); err != nil {
		return fmt.Errorf("atur default Node.js: %w", err)
	}
	return nil
}

// InstallRuntime memasang versi Node.js via nvm atau Python via uv.
func (m *Manager) InstallRuntime(ctx context.Context, runtime, version string) error {
	version = strings.TrimSpace(version)
	if err := validateInstallVersion(runtime, version); err != nil {
		return err
	}
	switch runtime {
	case "node":
		script := `set -eu; . "$NVM_DIR/nvm.sh"; nvm install "$1"`
		if _, err := m.runner.Run(ctx, "env", "NVM_DIR="+m.nvmDir, "bash", "-c", script, "_", version); err != nil {
			return fmt.Errorf("install Node.js %s: %w", version, err)
		}
		if _, err := m.runner.Run(ctx, "chmod", "-R", "a+rX", m.nvmDir); err != nil {
			return fmt.Errorf("atur izin nvm: %w", err)
		}
		return m.refreshNodeSymlinks(ctx)
	case "python":
		if _, err := m.runner.Run(ctx, "env", "UV_PYTHON_INSTALL_DIR="+m.uvPythonDir, m.uvBinary, "python", "install", version); err != nil {
			return fmt.Errorf("install Python %s: %w", version, err)
		}
		if _, err := m.runner.Run(ctx, "chmod", "-R", "a+rX", m.uvPythonDir); err != nil {
			return fmt.Errorf("atur izin Python: %w", err)
		}
		return nil
	}
	return errors.New("runtime tidak dikenal")
}

// UninstallRuntime menghapus versi Node.js atau Python yang tidak dipakai.
func (m *Manager) UninstallRuntime(ctx context.Context, runtime, version string) error {
	version = strings.TrimSpace(version)
	if err := validateInstallVersion(runtime, version); err != nil {
		return err
	}
	switch runtime {
	case "node":
		binDirs := discoverNodeBinDirsIn(m.nvmDir)
		binDir, ok := binDirs[version]
		if !ok {
			return fmt.Errorf("Node.js versi %s tidak terpasang", version)
		}
		exact := strings.TrimPrefix(filepath.Base(filepath.Dir(binDir)), "v")
		script := `set -eu; . "$NVM_DIR/nvm.sh" --no-use; nvm uninstall "$1"`
		if _, err := m.runner.Run(ctx, "env", "NVM_DIR="+m.nvmDir, "bash", "-c", script, "_", exact); err != nil {
			return fmt.Errorf("hapus Node.js %s: %w", version, err)
		}
		return m.refreshNodeSymlinks(ctx)
	case "python":
		if _, err := m.runner.Run(ctx, "env", "UV_PYTHON_INSTALL_DIR="+m.uvPythonDir, m.uvBinary, "python", "uninstall", version); err != nil {
			return fmt.Errorf("hapus Python %s: %w", version, err)
		}
		return nil
	}
	return errors.New("runtime tidak dikenal")
}

// UpdateRuntimeTool memperbarui tool uv atau nvm.
func (m *Manager) UpdateRuntimeTool(ctx context.Context, tool string) error {
	switch tool {
	case "uv":
		if _, err := m.runner.Run(ctx, m.uvBinary, "self", "update"); err == nil {
			return nil
		}
		script := `curl -LsSf --retry 3 https://astral.sh/uv/install.sh | env UV_INSTALL_DIR=/usr/local/bin sh`
		if _, err := m.runner.Run(ctx, "sh", "-c", script); err != nil {
			return fmt.Errorf("update uv: %w", err)
		}
		return nil
	case "nvm":
		if info, err := os.Stat(filepath.Join(m.nvmDir, ".git")); err == nil && info.IsDir() {
			if _, err := m.runner.Run(ctx, "git", "-C", m.nvmDir, "fetch", "--tags", "--force", "origin"); err != nil {
				return fmt.Errorf("fetch nvm: %w", err)
			}
			out, err := m.runner.Run(ctx, "sh", "-c", `git -C "$1" tag --sort=-v:refname | head -n1`, "_", m.nvmDir)
			if err != nil {
				return fmt.Errorf("cari tag nvm: %w", err)
			}
			tag := strings.TrimSpace(out)
			if tag == "" {
				return errors.New("tag nvm terbaru tidak ditemukan")
			}
			if _, err := m.runner.Run(ctx, "git", "-C", m.nvmDir, "checkout", "-f", tag); err != nil {
				return fmt.Errorf("checkout nvm %s: %w", tag, err)
			}
			return nil
		}
		script := `curl -fsSL https://raw.githubusercontent.com/nvm-sh/nvm/master/install.sh | env NVM_DIR="$1" bash`
		if _, err := m.runner.Run(ctx, "sh", "-c", script, "_", m.nvmDir); err != nil {
			return fmt.Errorf("update nvm: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("tool tidak dikenal: %q", tool)
	}
}

// NodeVersionKeys mengembalikan daftar versi Node terpasang di nvmDir.
func nodeVersionKeys(dir string) []string {
	keys := make([]string, 0, len(discoverNodeBinDirsIn(dir)))
	for key := range discoverNodeBinDirsIn(dir) {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
