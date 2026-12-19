package validate

import "testing"

func TestUsername(t *testing.T) {
	valid := []string{"admin", "a12", "user123456789012"}
	for _, name := range valid {
		if err := Username(name); err != nil {
			t.Errorf("Username(%q) error: %v", name, err)
		}
	}
	invalid := []string{"", "ab", "Admin", "1abc", "a-b", "a_b", "user1234567890123"}
	for _, name := range invalid {
		if err := Username(name); err == nil {
			t.Errorf("Username(%q) harus error", name)
		}
	}
}

func TestSubdomain(t *testing.T) {
	valid := []string{"abc", "blog", "my-app", "app123", "a12"}
	for _, label := range valid {
		if err := Subdomain(label); err != nil {
			t.Errorf("Subdomain(%q) error: %v", label, err)
		}
	}
	invalid := []string{"", "ab", "-abc", "abc-", "Abc", "a_b", "portofolio", "wirelab", "panel", "www", "sftp", "1234567890123456789012345678901"}
	for _, label := range invalid {
		if err := Subdomain(label); err == nil {
			t.Errorf("Subdomain(%q) harus error", label)
		}
	}
}

func TestSubdomainWithReserved(t *testing.T) {
	extra := map[string]bool{"existing": true}
	if err := SubdomainWithReserved("existing", extra); err == nil {
		t.Fatal("label reserved tambahan harus error")
	}
	if err := SubdomainWithReserved("blog", extra); err != nil {
		t.Fatalf("label biasa error: %v", err)
	}
	if !IsReservedSubdomain("panel", nil) || !IsReservedSubdomain("existing", extra) {
		t.Fatal("IsReservedSubdomain salah")
	}
}

func TestLimits(t *testing.T) {
	if err := Limits(256, 50); err != nil {
		t.Fatalf("limit valid error: %v", err)
	}
	if err := Limits(MinRAMMB, MinCPUPercent); err != nil {
		t.Fatalf("limit minimum error: %v", err)
	}
	if err := Limits(MinRAMMB-1, 50); err == nil {
		t.Fatal("RAM di bawah minimum harus error")
	}
	if err := Limits(256, MaxCPUPercent+1); err == nil {
		t.Fatal("CPU di atas maksimum harus error")
	}
}

func TestDiskMB(t *testing.T) {
	for _, valid := range []int{MinDiskMB, 1024, MaxDiskMB} {
		if err := DiskMB(valid); err != nil {
			t.Errorf("DiskMB(%d) error: %v", valid, err)
		}
	}
	for _, invalid := range []int{0, MinDiskMB - 1, MaxDiskMB + 1} {
		if err := DiskMB(invalid); err == nil {
			t.Errorf("DiskMB(%d) harus error", invalid)
		}
	}
}

func TestMaxTasks(t *testing.T) {
	for _, valid := range []int{MinMaxTasks, DefaultMaxTasks, MaxMaxTasks} {
		if err := MaxTasks(valid); err != nil {
			t.Errorf("MaxTasks(%d) error: %v", valid, err)
		}
	}
	for _, invalid := range []int{0, MinMaxTasks - 1, MaxMaxTasks + 1} {
		if err := MaxTasks(invalid); err == nil {
			t.Errorf("MaxTasks(%d) harus error", invalid)
		}
	}
}
