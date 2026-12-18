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
