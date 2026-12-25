package models

import (
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/crypto"
)

func TestSiteCredentialHooksEncryptAtRest(t *testing.T) {
	crypto.Init("site-hook-test-key-at-least-32-chars")
	site := &Site{
		ID:          "hook-site",
		Name:        "Hook",
		R2AccessKey: "access",
		R2SecretKey: "secret",
	}
	if err := site.BeforeSave(nil); err != nil {
		t.Fatal(err)
	}
	if !crypto.IsEncrypted(site.R2AccessKey) || !crypto.IsEncrypted(site.R2SecretKey) {
		t.Fatalf("expected ciphertext in DB-bound fields: %+v", site)
	}
	if strings.Contains(site.R2AccessKey, "access") || strings.Contains(site.R2SecretKey, "secret") {
		t.Fatal("plaintext leaked into encrypted fields")
	}
	encryptedAccess := site.R2AccessKey
	encryptedSecret := site.R2SecretKey
	if err := site.AfterSave(nil); err != nil {
		t.Fatal(err)
	}
	if site.R2AccessKey != "access" || site.R2SecretKey != "secret" {
		t.Fatalf("expected plaintext in memory after save: %+v", site)
	}

	site.R2AccessKey = encryptedAccess
	site.R2SecretKey = encryptedSecret
	if err := site.AfterFind(nil); err != nil {
		t.Fatal(err)
	}
	if site.R2AccessKey != "access" || site.R2SecretKey != "secret" {
		t.Fatalf("expected decrypted memory values: %+v", site)
	}

	if err := site.BeforeSave(nil); err != nil {
		t.Fatal(err)
	}
	again := site.R2AccessKey
	if err := site.BeforeSave(nil); err != nil {
		t.Fatal(err)
	}
	if again != site.R2AccessKey {
		t.Fatal("BeforeSave double-encrypted credentials")
	}
}
