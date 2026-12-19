package validate

import (
	"errors"
	"fmt"
	"regexp"
)

const (
	MinRAMMB         = 64
	MaxRAMMB         = 65536
	MinCPUPercent    = 1
	MaxCPUPercent    = 6400
	MinDiskMB        = 64
	MaxDiskMB        = 102400
	MinMaxDatabases  = 0
	MaxMaxDatabases  = 50
	MinMaxSubdomains = 0
	MaxMaxSubdomains = 50
	DefaultMaxTasks  = 512
	MinMaxTasks      = 32
	MaxMaxTasks      = 4096
)

var usernameRe = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}$`)
var subdomainRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,28}[a-z0-9]$`)
var databaseLabelRe = regexp.MustCompile(`^[a-z0-9_]{1,24}$`)

var ReservedSubdomains = map[string]bool{
	"panel":      true,
	"www":        true,
	"db":         true,
	"sftp":       true,
	"ftp":        true,
	"api":        true,
	"mail":       true,
	"smtp":       true,
	"imap":       true,
	"pop":        true,
	"ns1":        true,
	"ns2":        true,
	"portofolio": true,
	"wirelab":    true,
}

// Username memvalidasi username panel: 3-16 karakter, huruf kecil dan angka, diawali huruf.
func Username(s string) error {
	if !usernameRe.MatchString(s) {
		return errors.New("username harus 3-16 karakter, huruf kecil dan angka, diawali huruf")
	}
	return nil
}

// IsReservedSubdomain memeriksa label reserved bawaan dan tambahan dari config.
func IsReservedSubdomain(s string, extra map[string]bool) bool {
	return ReservedSubdomains[s] || extra[s]
}

// Subdomain memvalidasi label subdomain user.
func Subdomain(s string) error {
	return SubdomainWithReserved(s, nil)
}

// SubdomainWithReserved memvalidasi label subdomain user termasuk daftar reserved tambahan.
func SubdomainWithReserved(s string, extra map[string]bool) error {
	if len(s) < 3 || len(s) > 30 || !subdomainRe.MatchString(s) {
		return errors.New("subdomain harus 3-30 karakter, huruf kecil, angka, atau strip, tanpa strip di awal/akhir")
	}
	if IsReservedSubdomain(s, extra) {
		return fmt.Errorf("subdomain %q reserved", s)
	}
	return nil
}

// DiskMB memvalidasi kuota disk per user dalam MB.
func DiskMB(diskMB int) error {
	if diskMB < MinDiskMB || diskMB > MaxDiskMB {
		return fmt.Errorf("disk harus %d-%d MB", MinDiskMB, MaxDiskMB)
	}
	return nil
}

// DatabaseLabel memvalidasi label database user.
func DatabaseLabel(s string) error {
	if !databaseLabelRe.MatchString(s) {
		return errors.New("label database harus 1-24 karakter, huruf kecil, angka, atau underscore")
	}
	return nil
}

// MaxDatabases memvalidasi kuota maksimal database per user.
func MaxDatabases(n int) error {
	if n < MinMaxDatabases || n > MaxMaxDatabases {
		return fmt.Errorf("maks database harus %d-%d", MinMaxDatabases, MaxMaxDatabases)
	}
	return nil
}

// MaxSubdomains memvalidasi kuota maksimal subdomain per user.
func MaxSubdomains(n int) error {
	if n < MinMaxSubdomains || n > MaxMaxSubdomains {
		return fmt.Errorf("maks subdomain harus %d-%d", MinMaxSubdomains, MaxMaxSubdomains)
	}
	return nil
}

// MaxTasks memvalidasi batas proses/tasks per user.
func MaxTasks(n int) error {
	if n < MinMaxTasks || n > MaxMaxTasks {
		return fmt.Errorf("maks tasks harus %d-%d", MinMaxTasks, MaxMaxTasks)
	}
	return nil
}

// Limits memvalidasi batas RAM dan CPU per user.
func Limits(ramMB, cpuPercent int) error {
	if ramMB < MinRAMMB || ramMB > MaxRAMMB {
		return fmt.Errorf("RAM harus %d-%d MB", MinRAMMB, MaxRAMMB)
	}
	if cpuPercent < MinCPUPercent || cpuPercent > MaxCPUPercent {
		return fmt.Errorf("CPU harus %d-%d persen", MinCPUPercent, MaxCPUPercent)
	}
	return nil
}
