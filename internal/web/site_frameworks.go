package web

import "strings"

type siteFrameworkOption struct {
	Key         string
	Label       string
	Type        string
	Subdir      string
	Description string
}

var siteFrameworkOptions = []siteFrameworkOption{
	{Key: "static", Label: "Static (HTML/CSS/JS)", Type: "static", Description: "Sajikan file static dari root situs."},
	{Key: "php", Label: "PHP Native", Type: "php", Description: "PHP-FPM dengan document root root situs."},
	{Key: "laravel", Label: "Laravel", Type: "php", Subdir: "public", Description: "Document root public/, fallback ke public/index.php."},
	{Key: "codeigniter4", Label: "CodeIgniter 4", Type: "php", Subdir: "public", Description: "Document root public/, fallback ke public/index.php."},
	{Key: "codeigniter3", Label: "CodeIgniter 3", Type: "php", Description: "Document root root situs, fallback ke index.php."},
	{Key: "custom", Label: "PHP Lainnya (custom docroot)", Type: "php", Description: "Pilih subfolder document root sendiri, misal public, webroot, atau public_html."},
}

func siteFrameworkByKey(key string) (siteFrameworkOption, bool) {
	for _, opt := range siteFrameworkOptions {
		if opt.Key == key {
			return opt, true
		}
	}
	return siteFrameworkOption{}, false
}

func frameworkLabel(framework, siteType string) string {
	if framework == "" {
		framework = siteType
	}
	switch framework {
	case "static":
		return "Static"
	case "php":
		return "PHP"
	case "laravel":
		return "Laravel"
	case "codeigniter4":
		return "CodeIgniter 4"
	case "codeigniter3":
		return "CodeIgniter 3"
	case "custom":
		return "PHP Custom"
	default:
		if siteType == "php" {
			return "PHP"
		}
		return "Static"
	}
}

func validCustomDocRoot(subdir string) (string, bool) {
	raw := strings.TrimSpace(subdir)
	if strings.HasPrefix(raw, "/") || len(raw) > 120 || strings.ContainsAny(raw, "\\\x00\r\n") {
		return "", false
	}
	subdir = strings.Trim(raw, "/")
	if subdir == "" {
		return "", true
	}
	for _, part := range strings.Split(subdir, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", false
		}
		for _, r := range part {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.') {
				return "", false
			}
		}
	}
	return subdir, true
}
