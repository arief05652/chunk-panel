package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/arief05652/chunk-panel/internal/validate"
)

func (m *Manager) pythonVenvDir(username, workdir string) string {
	return filepath.Join(m.HomeDir(username), filepath.FromSlash(workdir), ".venv")
}

func (m *Manager) runAsWebUser(ctx context.Context, username, workdir string, env []string, name string, args ...string) (string, error) {
	workdirAbs := filepath.Join(m.HomeDir(username), filepath.FromSlash(workdir))
	osName := OSUsername(username)
	unit := fmt.Sprintf("chunk-panel-deps-%d-%d", os.Getpid(), time.Now().UnixNano())
	cmdArgs := []string{
		"--quiet",
		"--wait",
		"--pipe",
		"--collect",
		"--unit=" + unit,
		"--property=Type=exec",
		"--uid=" + osName,
		"--gid=" + osName,
		"--working-directory=" + workdirAbs,
	}
	for _, item := range env {
		cmdArgs = append(cmdArgs, "--setenv="+item)
	}
	cmdArgs = append(cmdArgs, name)
	cmdArgs = append(cmdArgs, args...)
	return m.runner.Run(ctx, "systemd-run", cmdArgs...)
}

func (m *Manager) ensurePythonVenv(ctx context.Context, username, workdir, version string) error {
	binDir, err := m.runtimeBinDir("python", version)
	if err != nil {
		return err
	}
	venvDir := m.pythonVenvDir(username, workdir)
	if info, err := os.Stat(filepath.Join(venvDir, "bin", "python")); err == nil && !info.IsDir() {
		return nil
	}
	env := []string{
		"HOME=" + m.HomeDir(username),
		"PATH=" + binDir + ":/usr/local/bin:/usr/bin:/bin",
		"UV_PYTHON_INSTALL_DIR=" + m.uvPythonDir,
	}
	if _, err := m.runAsWebUser(ctx, username, workdir, env, m.uvBinary, "venv", "--python", filepath.Join(binDir, "python3"), venvDir); err != nil {
		return fmt.Errorf("siapkan venv Python %s: %w", version, err)
	}
	return nil
}

func (m *Manager) npmCacheDir(username string) (string, func()) {
	u, err := user.Lookup(OSUsername(username))
	if err != nil {
		return filepath.Join(m.HomeDir(username), ".npm"), func() {}
	}
	uid, uidErr := strconv.Atoi(u.Uid)
	gid, gidErr := strconv.Atoi(u.Gid)
	if uidErr != nil || gidErr != nil {
		return filepath.Join(m.HomeDir(username), ".npm"), func() {}
	}
	dir, err := os.MkdirTemp("", "chunk-panel-npm-")
	if err != nil {
		return filepath.Join(m.HomeDir(username), ".npm"), func() {}
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		_ = os.RemoveAll(dir)
		return filepath.Join(m.HomeDir(username), ".npm"), func() {}
	}
	return dir, func() { _ = os.RemoveAll(dir) }
}

// InstallAppDependencies memasang requirements.txt (Python) atau package.json (Node) sebagai user app.
func (m *Manager) InstallAppDependencies(ctx context.Context, username, workdir, runtime, runtimeVersion string) (string, error) {
	if err := validate.Username(username); err != nil {
		return "", err
	}
	if err := validateAppWorkdir(workdir); err != nil {
		return "", err
	}
	if runtime != "python" && runtime != "node" && runtime != "php" {
		return "", fmt.Errorf("runtime aplikasi tidak dikenal: %q", runtime)
	}
	if !validRuntimeVersion(runtimeVersion) {
		return "", fmt.Errorf("versi runtime tidak valid: %q", runtimeVersion)
	}
	workdirAbs := filepath.Join(m.HomeDir(username), filepath.FromSlash(workdir))
	switch runtime {
	case "python":
		if err := m.ensurePythonVenv(ctx, username, workdir, runtimeVersion); err != nil {
			return "", err
		}
		reqPath := filepath.Join(workdirAbs, "requirements.txt")
		if info, err := os.Stat(reqPath); err != nil || info.IsDir() {
			return "", errors.New("requirements.txt tidak ditemukan di working directory")
		}
		binDir, err := m.runtimeBinDir("python", runtimeVersion)
		if err != nil {
			return "", err
		}
		venvDir := m.pythonVenvDir(username, workdir)
		env := []string{
			"HOME=" + m.HomeDir(username),
			"PATH=" + filepath.Join(venvDir, "bin") + ":" + binDir + ":/usr/local/bin:/usr/bin:/bin",
			"UV_PYTHON_INSTALL_DIR=" + m.uvPythonDir,
		}
		out, err := m.runAsWebUser(ctx, username, workdir, env, m.uvBinary, "--no-cache", "pip", "install", "--python", filepath.Join(venvDir, "bin", "python"), "-r", reqPath)
		if err != nil {
			return out, fmt.Errorf("install dependency Python: %w", err)
		}
		return out, nil
	case "node":
		pkgPath := filepath.Join(workdirAbs, "package.json")
		if info, err := os.Stat(pkgPath); err != nil || info.IsDir() {
			return "", errors.New("package.json tidak ditemukan di working directory")
		}
		binDir, err := m.runtimeBinDir("node", runtimeVersion)
		if err != nil {
			return "", err
		}
		cacheDir, cleanup := m.npmCacheDir(username)
		defer cleanup()
		env := []string{
			"HOME=" + m.HomeDir(username),
			"PATH=" + binDir + ":/usr/local/bin:/usr/bin:/bin",
			"npm_config_cache=" + cacheDir,
			"npm_config_update_notifier=false",
		}
		args := []string{"install", "--no-audit", "--no-fund"}
		if info, err := os.Stat(filepath.Join(workdirAbs, "package-lock.json")); err == nil && !info.IsDir() {
			args = []string{"ci", "--no-audit", "--no-fund"}
		}
		out, err := m.runAsWebUser(ctx, username, workdir, env, "npm", args...)
		if err != nil {
			return out, fmt.Errorf("install dependency Node.js: %w", err)
		}
		return out, nil
	case "php":
		composerPath := filepath.Join(workdirAbs, "composer.json")
		if info, err := os.Stat(composerPath); err != nil || info.IsDir() {
			return "", errors.New("composer.json tidak ditemukan di working directory")
		}
		binDir, err := m.ensurePHPWrapperDir(runtimeVersion)
		if err != nil {
			return "", err
		}
		env := []string{
			"HOME=" + m.HomeDir(username),
			"PATH=" + binDir + ":/usr/local/bin:/usr/bin:/bin",
			"COMPOSER_HOME=" + filepath.Join(m.HomeDir(username), ".composer"),
			"COMPOSER_CACHE_DIR=" + filepath.Join(m.HomeDir(username), ".cache", "composer"),
			"COMPOSER_NO_INTERACTION=1",
		}
		out, err := m.runAsWebUser(ctx, username, workdir, env, "composer", "install", "--no-interaction", "--prefer-dist", "--optimize-autoloader")
		if err != nil {
			return out, fmt.Errorf("install dependency PHP: %w", err)
		}
		return out, nil
	}
	return "", errors.New("runtime tidak dikenal")
}
