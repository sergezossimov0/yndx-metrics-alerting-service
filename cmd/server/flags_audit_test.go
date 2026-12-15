package main

import (
	"testing"
)

func TestResolveConfig_AuditDisabledByDefault(t *testing.T) {
	unsetAllServerEnv(t)
	withArgs(t, []string{})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.auditFile != "" || got.auditURL != "" {
		t.Fatalf("expected audit disabled, got file=%q url=%q", got.auditFile, got.auditURL)
	}
}

func TestResolveConfig_AuditFlags(t *testing.T) {
	unsetAllServerEnv(t)
	withArgs(t, []string{"--audit-file=/var/log/audit.log", "--audit-url=http://audit.local/events"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.auditFile != "/var/log/audit.log" || got.auditURL != "http://audit.local/events" {
		t.Fatalf("unexpected audit config: file=%q url=%q", got.auditFile, got.auditURL)
	}
}

func TestResolveConfig_AuditEnvTakesPrecedenceOverFlags(t *testing.T) {
	unsetAllServerEnv(t)
	t.Setenv("AUDIT_FILE", "/env/audit.log")
	t.Setenv("AUDIT_URL", "https://env.local/audit")
	withArgs(t, []string{"--audit-file=/flag/audit.log", "--audit-url=http://flag.local/audit"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.auditFile != "/env/audit.log" || got.auditURL != "https://env.local/audit" {
		t.Fatalf("expected env values, got file=%q url=%q", got.auditFile, got.auditURL)
	}
}

func TestResolveConfig_EmptyAuditEnvKeepsFlags(t *testing.T) {
	unsetAllServerEnv(t)
	t.Setenv("AUDIT_FILE", "")
	t.Setenv("AUDIT_URL", "")
	withArgs(t, []string{"--audit-file=/flag/audit.log", "--audit-url=http://flag.local/audit"})

	got, err := resolveConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.auditFile != "/flag/audit.log" || got.auditURL != "http://flag.local/audit" {
		t.Fatalf("expected flag values, got file=%q url=%q", got.auditFile, got.auditURL)
	}
}

func TestResolveConfig_InvalidAuditURLReturnsError(t *testing.T) {
	for _, raw := range []string{"ftp://audit.local/x", "localhost:8080/audit", "http://", "/audit", "::bad"} {
		t.Run(raw, func(t *testing.T) {
			unsetAllServerEnv(t)
			withArgs(t, []string{"--audit-url=" + raw})

			if _, err := resolveConfig(); err == nil {
				t.Fatalf("expected error for audit URL %q", raw)
			}
		})
	}
}

func TestResolveConfig_InvalidAuditURLFromEnvReturnsError(t *testing.T) {
	unsetAllServerEnv(t)
	t.Setenv("AUDIT_URL", "not a url")
	withArgs(t, []string{})

	if _, err := resolveConfig(); err == nil {
		t.Fatal("expected error for invalid AUDIT_URL")
	}
}
