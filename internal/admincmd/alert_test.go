package admincmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openAlertTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite memory db: %v", err)
	}
	if err := db.AutoMigrate(&settingsstore.SettingRecord{}); err != nil {
		t.Fatalf("migrate settings table: %v", err)
	}
	return db
}

func TestSendAlertUsesDatabaseSMTPSetting(t *testing.T) {
	db := openAlertTestDB(t)
	store := settingsstore.New(db)
	if _, err := store.Upsert(constants.SettingKeySMTPConfig, jsonmap.JSON{
		"enabled":   true,
		"host":      "smtp.resend.com",
		"port":      587,
		"username":  "resend",
		"password":  "re_test_key",
		"from":      "noreply@agisoftlab.com",
		"from_name": "Agisoftlib",
		"use_tls":   true,
		"use_ssl":   false,
	}); err != nil {
		t.Fatalf("seed smtp_config: %v", err)
	}

	var gotCfg config.EmailConfig
	var gotTo, gotSubject, gotBody string
	var out bytes.Buffer
	err := sendAlert(
		[]string{"--to", "ops@example.com", "--subject", "Down", "--body=-"},
		config.EmailConfig{Enabled: false, Host: "smtp.fallback.local"},
		db,
		strings.NewReader("service down details"),
		&out,
		func(cfg config.EmailConfig, toEmail, subject, body string) error {
			gotCfg = cfg
			gotTo = toEmail
			gotSubject = subject
			gotBody = body
			return nil
		},
	)
	if err != nil {
		t.Fatalf("sendAlert returned error: %v", err)
	}
	if !gotCfg.Enabled || gotCfg.Host != "smtp.resend.com" || gotCfg.Port != 587 {
		t.Fatalf("unexpected resolved email config: %+v", gotCfg)
	}
	if gotTo != "ops@example.com" || gotSubject != "Down" || gotBody != "service down details" {
		t.Fatalf("unexpected email fields: to=%q subject=%q body=%q", gotTo, gotSubject, gotBody)
	}
	if !strings.Contains(out.String(), "ops@example.com") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
}

func TestSendAlertFallsBackToConfigWhenDBMissing(t *testing.T) {
	var gotCfg config.EmailConfig
	var out bytes.Buffer
	err := sendAlert(
		[]string{"--to=ops@example.com", "--body", "disk high"},
		config.EmailConfig{Enabled: true, Host: "smtp.example.com", Port: 465, UseSSL: true},
		nil,
		strings.NewReader(""),
		&out,
		func(cfg config.EmailConfig, _, _, _ string) error {
			gotCfg = cfg
			return nil
		},
	)
	if err != nil {
		t.Fatalf("sendAlert returned error: %v", err)
	}
	if !gotCfg.Enabled || gotCfg.Host != "smtp.example.com" || gotCfg.Port != 465 {
		t.Fatalf("unexpected fallback email config: %+v", gotCfg)
	}
}

func TestSendAlertValidationAndErrors(t *testing.T) {
	var out bytes.Buffer
	noopSend := func(config.EmailConfig, string, string, string) error { return nil }

	if err := sendAlert([]string{"--body", "hi"}, config.EmailConfig{Enabled: true}, nil, strings.NewReader(""), &out, noopSend); err == nil {
		t.Fatal("expected error for missing --to")
	}

	if err := sendAlert([]string{"--to", "ops@example.com"}, config.EmailConfig{Enabled: false}, nil, strings.NewReader(""), &out, noopSend); err == nil {
		t.Fatal("expected error when email disabled")
	}

	wantErr := errors.New("smtp failure")
	err := sendAlert([]string{"--to", "ops@example.com"}, config.EmailConfig{Enabled: true}, nil, strings.NewReader(""), &out, func(config.EmailConfig, string, string, string) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
}
