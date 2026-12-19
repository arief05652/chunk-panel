package system

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// RuntimeVersions berisi versi runtime yang terdeteksi di server.
type RuntimeVersions struct {
	PHP    []string `json:"php"`
	Node   []string `json:"node"`
	Python []string `json:"python"`
}

var (
	runtimeVersionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
	phpFPMNameRe     = regexp.MustCompile(`^php-fpm([0-9]+\.[0-9]+)$`)
	phpCLINameRe     = regexp.MustCompile(`^php([0-9]+\.[0-9]+)$`)
	nodeDirRe        = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)$`)
	pythonDirRe      = regexp.MustCompile(`^(?:cpython-)?([0-9]+(?:\.[0-9]+)*)`)
)

func validRuntimeVersion(version string) bool {
	return runtimeVersionRe.MatchString(version)
}

func parseVersionParts(version string) []int {
	parts := strings.Split(version, ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func compareVersions(a, b string) int {
	ap, bp := parseVersionParts(a), parseVersionParts(b)
	for i := 0; i < len(ap) || i < len(bp); i++ {
		av, bv := 0, 0
		if i < len(ap) {
			av = ap[i]
		}
		if i < len(bp) {
			bv = bp[i]
		}
		if av > bv {
			return 1
		}
		if av < bv {
			return -1
		}
	}
	return 0
}

func sortedVersionsDesc(versions []string) []string {
	sort.Slice(versions, func(i, j int) bool {
		return compareVersions(versions[i], versions[j]) > 0
	})
	return versions
}

func discoverPHPBinaries() map[string]string {
	out := map[string]string{}
	for _, dir := range []string{"/usr/sbin", "/usr/local/sbin", "/usr/bin", "/usr/local/bin"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			match := phpFPMNameRe.FindStringSubmatch(entry.Name())
			if match == nil {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			if _, exists := out[match[1]]; !exists {
				out[match[1]] = path
			}
		}
	}
	return out
}

func discoverPHPCLIBinaries() map[string]string {
	out := map[string]string{}
	for _, dir := range []string{"/usr/bin", "/usr/local/bin"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			match := phpCLINameRe.FindStringSubmatch(entry.Name())
			if match == nil {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			if _, exists := out[match[1]]; !exists {
				out[match[1]] = path
			}
		}
	}
	return out
}

func discoverNodeBinDirs() map[string]string {
	return discoverNodeBinDirsIn("/opt/nvm")
}

func discoverNodeBinDirsIn(nvmDir string) map[string]string {
	root := filepath.Join(nvmDir, "versions", "node")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type candidate struct {
		version string
		dir     string
	}
	best := map[string]candidate{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		match := nodeDirRe.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		binDir := filepath.Join(root, entry.Name(), "bin")
		if info, err := os.Stat(filepath.Join(binDir, "node")); err != nil || info.IsDir() {
			continue
		}
		full := match[1] + "." + match[2] + "." + match[3]
		major := match[1]
		if prev, ok := best[major]; !ok || compareVersions(full, prev.version) > 0 {
			best[major] = candidate{version: full, dir: binDir}
		}
	}
	out := map[string]string{}
	for major, cand := range best {
		out[major] = cand.dir
	}
	return out
}

func discoverPythonBinDirs() map[string]string {
	return discoverPythonBinDirsIn("/opt/uv/python")
}

func discoverPythonBinDirsIn(root string) map[string]string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	type candidate struct {
		version string
		dir     string
	}
	best := map[string]candidate{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		match := pythonDirRe.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		binDir := filepath.Join(root, entry.Name(), "bin")
		if info, err := os.Stat(filepath.Join(binDir, "python3")); err != nil || info.IsDir() {
			continue
		}
		full := match[1]
		parts := strings.Split(full, ".")
		if len(parts) < 2 {
			continue
		}
		key := parts[0] + "." + parts[1]
		if prev, ok := best[key]; !ok || compareVersions(full, prev.version) > 0 {
			best[key] = candidate{version: full, dir: binDir}
		}
	}
	out := map[string]string{}
	for key, cand := range best {
		out[key] = cand.dir
	}
	return out
}

func discoverRuntimeVersions() RuntimeVersions {
	phpBinaries := discoverPHPBinaries()
	nodeDirs := discoverNodeBinDirs()
	pythonDirs := discoverPythonBinDirs()
	var out RuntimeVersions
	for version := range phpBinaries {
		out.PHP = append(out.PHP, version)
	}
	for version := range nodeDirs {
		out.Node = append(out.Node, version)
	}
	for version := range pythonDirs {
		out.Python = append(out.Python, version)
	}
	sortedVersionsDesc(out.PHP)
	sortedVersionsDesc(out.Node)
	sortedVersionsDesc(out.Python)
	return out
}

func resolveRuntimeBinDir(runtime, version string) (string, error) {
	if !validRuntimeVersion(version) {
		return "", fmt.Errorf("versi runtime tidak valid: %q", version)
	}
	switch runtime {
	case "node":
		dir := discoverNodeBinDirs()[version]
		if dir == "" {
			return "", fmt.Errorf("Node.js versi %s tidak tersedia", version)
		}
		return dir, nil
	case "python":
		dir := discoverPythonBinDirs()[version]
		if dir == "" {
			return "", fmt.Errorf("Python versi %s tidak tersedia", version)
		}
		return dir, nil
	default:
		return "", fmt.Errorf("runtime tidak dikenal: %q", runtime)
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}
