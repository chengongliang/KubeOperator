package encrypt

import (
	"encoding/base64"
	"testing"

	"github.com/spf13/viper"
)

func TestStringEncryptDecryptRoundTrip(t *testing.T) {
	viper.Set("encrypt.key", "KubeOperator@202")

	cipher, err := StringEncrypt("kubepi-secret-123")
	if err != nil {
		t.Fatalf("StringEncrypt failed: %v", err)
	}
	plain, err := StringDecrypt(cipher)
	if err != nil {
		t.Fatalf("StringDecrypt failed: %v", err)
	}
	if plain != "kubepi-secret-123" {
		t.Fatalf("round-trip mismatch: got %q", plain)
	}
}

func TestStringDecryptEdgeCasesNoPanic(t *testing.T) {
	viper.Set("encrypt.key", "KubeOperator@202")

	if p, err := StringDecrypt(""); err != nil || p != "" {
		t.Fatalf("expected empty decrypt -> (\"\", nil), got (%q, %v)", p, err)
	}
	short := base64.StdEncoding.EncodeToString([]byte("abc"))
	if _, err := StringDecrypt(short); err == nil {
		t.Fatalf("expected error for short ciphertext")
	}
	badPad := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if _, err := StringDecrypt(badPad); err == nil {
		t.Fatalf("expected error for invalid padding")
	}
}
