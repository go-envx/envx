package secrets

import (
	"bytes"
	"strings"
	"testing"

	"github.com/go-envx/envx/v2/app/internal/lib/crypt/age"
	"github.com/go-envx/envx/v2/app/internal/lib/crypt/naclbox"
)

// FuzzEnvelopeRoundTrip verifies every encodable algorithm and payload decodes
// back unchanged.
func FuzzEnvelopeRoundTrip(f *testing.F) {
	f.Add("age-pq1", []byte{1, 2, 3})
	f.Add("naclbox", []byte("payload"))
	f.Fuzz(func(t *testing.T, algorithm string, payload []byte) {
		encoded, err := envelope{algorithm: algorithm, payload: payload}.encode()
		if err != nil {
			return
		}
		if !isEnvelope(encoded) || strings.ContainsAny(encoded, " \n") {
			t.Fatalf("encode(%q) = %q, not a single-token envelope", algorithm, encoded)
		}
		env, err := decodeEnvelope(encoded)
		if err != nil || env.algorithm != algorithm || !bytes.Equal(env.payload, payload) {
			t.Errorf("decode(%q) = %+v, %v", encoded, env, err)
		}
	})
}

// TestOpenEnvelope verifies stored values are dispatched to a registered
// decrypter and rejected when unencrypted, malformed, unsupported, or
// inconsistent with the group's public key.
func TestOpenEnvelope(t *testing.T) {
	t.Parallel()
	ref := Reference{Group: "api", Key: "TOKEN"}
	ciphers, err := NewCiphers(age.Algorithm, age.Cipher{}, naclbox.Cipher{})
	if err != nil {
		t.Fatalf("NewCiphers: %v", err)
	}
	agePub := "age-pq1-public-key:00000000:age1pq1example"
	naclPub := "nacl-box-public-key:00000000:abc"

	tests := []struct {
		name      string
		stored    string
		publicKey string
		wantAlg   string
		wantErr   string
	}{
		{
			name:      "age envelope with matching public key",
			stored:    "encrypted-age-pq1:00000000:AAEC",
			publicKey: agePub,
			wantAlg:   age.Algorithm,
		},
		{
			name:      "nacl-box envelope with matching public key",
			stored:    "encrypted-nacl-box:00000000:AAEC",
			publicKey: naclPub,
			wantAlg:   naclbox.Algorithm,
		},
		{
			name:    "nacl-box envelope without public key",
			stored:  "encrypted-nacl-box:00000000:AAEC",
			wantAlg: naclbox.Algorithm,
		},
		{
			name:      "plaintext value",
			stored:    "plaintext",
			publicKey: agePub,
			wantErr:   "not encrypted",
		},
		{
			name:      "malformed envelope",
			stored:    "encrypted-age-pq1:",
			publicKey: agePub,
			wantErr:   "malformed ciphertext envelope",
		},
		{
			name:      "unsupported algorithm",
			stored:    "encrypted-rot13:00000000:AAEC",
			publicKey: agePub,
			wantErr:   `unsupported algorithm "rot13"`,
		},
		{
			name:      "envelope disagrees with group public key",
			stored:    "encrypted-nacl-box:00000000:AAEC",
			publicKey: agePub,
			wantErr:   "group's public key uses",
		},
		{
			name:      "envelope for another keypair",
			stored:    "encrypted-age-pq1:11111111:AAEC",
			publicKey: agePub,
			wantErr:   "not the group's public key",
		},
		{
			name:      "unsupported group public key",
			stored:    "encrypted-age-pq1:00000000:AAEC",
			publicKey: "rot13-public-key:abc",
			wantErr:   "unsupported public key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opened, err := ciphers.openEnvelope(ref, tt.stored, tt.publicKey)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("openEnvelope(%q): %v", tt.stored, err)
				}
				if opened.decrypter.Algorithm() != tt.wantAlg {
					t.Errorf(
						"decrypter algorithm = %q, want %q",
						opened.decrypter.Algorithm(), tt.wantAlg,
					)
				}
				if len(opened.payload) == 0 {
					t.Error("payload is empty")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf(
					"openEnvelope(%q) error = %v, want %q",
					tt.stored, err, tt.wantErr,
				)
			}
		})
	}
}

// TestValidateEnvelope verifies values without the envelope prefix pass, since
// plaintext is reported by validate and fixed by `secrets encrypt`, while
// malformed envelopes are rejected.
func TestValidateEnvelope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		stored  string
		wantErr bool
	}{
		{stored: "plaintext"},
		{stored: "encrypted-age-pq1:00000000:AAEC"},
		{stored: "encrypted-age-pq1:", wantErr: true},
		{stored: "encrypted-age-pq1", wantErr: true},
		{stored: "encrypted-:00000000:AA", wantErr: true},
		{stored: "encrypted-age-pq1:00000000:AA==", wantErr: true},
		{stored: "encrypted-age-pq1:a:b", wantErr: true},
		{stored: "encrypted-age-pq1:AAEC", wantErr: true},
		{stored: "encrypted-age-pq1:0000:AAEC", wantErr: true},
		{stored: "encrypted-age-pq1:00000000:AAEC:x", wantErr: true},
	}
	for _, tt := range tests {
		if err := ValidateEnvelope(tt.stored); (err != nil) != tt.wantErr {
			t.Errorf("ValidateEnvelope(%q) = %v, wantErr %v", tt.stored, err, tt.wantErr)
		}
	}
}
