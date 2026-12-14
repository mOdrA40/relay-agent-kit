package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestStandardWebhooksSigningVector(t *testing.T) {
	// Public fixture from Standard Webhooks, libraries/php/tests/WebhookTest.php.
	secret, err := base64.StdEncoding.DecodeString("MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	got := signature(secret, "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Fatal("signature differs from published vector")
	}
}

func TestSigningAuthenticatesRawBodyAndMetadata(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	const id = "48fd288e-e765-4a36-a959-6d676ea6aa00"
	const timestamp = int64(1760000000)
	const body = "{\n  \"value\": \"café\"\n}\n"

	version, encoded, ok := strings.Cut(signature(secret, id, timestamp, []byte(body)), ",")
	if !ok || version != "v1" {
		t.Fatal("unexpected signature version")
	}
	signed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		t.Fatal("signature is not standard base64")
	}
	for _, tc := range []struct {
		name string
		id   string
		at   int64
		body string
		want bool
	}{
		{"exact", id, timestamp, body, true},
		{"event ID changed", "48fd288e-e765-4a36-a959-6d676ea6aa01", timestamp, body, false},
		{"timestamp changed", id, timestamp + 1, body, false},
		{"value changed", id, timestamp, strings.Replace(body, "café", "cafe", 1), false},
		{"equivalent JSON reserialized", id, timestamp, `{"value":"café"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reference := hmac.New(sha256.New, secret)
			_, _ = fmt.Fprintf(reference, "%s.%d.%s", tc.id, tc.at, tc.body)
			if got := hmac.Equal(signed, reference.Sum(nil)); got != tc.want {
				t.Fatalf("signature verification = %v, want %v", got, tc.want)
			}
		})
	}
}
