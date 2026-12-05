package sensitive

import (
	"strings"
	"testing"
	"time"
)

func TestIsSensitive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want bool
	}{
		// hits
		{name: "github classic token", text: "ghp_1234567890ab", want: true},
		{name: "github pat", text: "github_pat_abcdefghijklmnop", want: true},
		{name: "aws access key", text: "AKIAIOSFODNN7EXAMPLE", want: true},
		{name: "stripe secret", text: "sk_live_abcdefghijklmnopqrst", want: true},
		{name: "slack token", text: "xoxb-1234567890-abcdefghij", want: true},
		{name: "openai sk key", text: "sk-" + strings.Repeat("a1", 20), want: true},
		{name: "pem private key", text: "-----BEGIN RSA PRIVATE KEY-----\nMIIE...", want: true},
		{name: "jwt", text: "eyJhbGciOiJIUzI1NiJ9.payload.sig", want: true},
		{name: "labelled password eq", text: "PASSWORD=Xk9mP2vL5nQ8wR", want: true},
		{name: "labelled secret colon yaml", text: "secret: Xk9mP2vL5nQ8wRxx", want: true},
		{name: "db pass label", text: "DB_PASS=Xk9mP2vL5nQ8wR", want: true},
		{name: "authorization bearer", text: "Authorization: Bearer aBcdefghijklmnop1", want: true},
		{name: "bare bearer", text: "Bearer aBcdefghijklmnop1", want: true},
		{name: "cred url", text: "https://user:s3cretpass@db.example.com/x", want: true},
		{name: "bare cred localhost", text: "alice:s3cret1@localhost:5432/db", want: true},
		{name: "card visa", text: "4111111111111111", want: true},
		{name: "card spaced", text: "4111 1111 1111 1111", want: true},
		{name: "card amex", text: "378282246310005", want: true},
		{name: "otpauth", text: "otpauth://totp/Example:alice@example.com?secret=JBSWY3DPEHPK3PXP", want: true},
		{name: "sshpass", text: "sshpass -p 'S3cretPass!' ssh host", want: true},
		{name: "mysql -p", text: "mysql -u root -pS3cretPass1 dbname", want: true},
		{name: "curl -u", text: "curl -u alice:S3cretPass https://example.com", want: true},
		{name: "discord webhook", text: "https://discord.com/api/webhooks/123456789012345678/" + strings.Repeat("a", 60), want: true},
		{name: "secret in config blob", text: "HOST=db.internal\nPORT=5432\nPASSWORD=Xk9mP2vL5nQ8wR\nDEBUG=false", want: true},

		// non-hits
		{name: "empty", text: "", want: false},
		{name: "short", text: "short", want: false},
		{name: "bare password", text: "Tr0ub4dor&3", want: false},
		{name: "url", text: "https://github.com/kaliv0/homie", want: false},
		{name: "youtube", text: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", want: false},
		{name: "filename", text: "report_2024_final.pdf", want: false},
		{name: "version", text: "v1.2.1", want: false},
		{name: "timestamp", text: "2024-01-15T10:30:00Z", want: false},
		{name: "hex color", text: "#FF5733", want: false},
		{name: "email", text: "clipman@clipman.com", want: false},
		{name: "ssh public key", text: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJustAPublicKeyNotSecret", want: false},
		{name: "stripe publishable", text: "pk_live_abcdefghijklmnopqrst", want: false},
		{name: "prose secret colon", text: "the secret: consistency across teams", want: false},
		{name: "code labelled call", text: "token = self.get_token()", want: false},
		{name: "css sk class", text: "sk-fading-circle", want: false},
		{name: "luhn invalid", text: "4111111111111112", want: false},
		{name: "random digits", text: "1234567890123456", want: false},
		{name: "benign config", text: "HOST=db.internal\nPORT=5432\nDEBUG=false", want: false},
		{name: "placeholder password", text: "password=changeme123", want: false},
		{name: "query param password", text: "https://example.com/login?password=Xk9mP2vL5nQ8wR", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := IsSensitive(tt.text)
			if got != tt.want {
				t.Errorf("IsSensitive(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

func TestIsSensitive_scanLimit(t *testing.T) {
	t.Parallel()
	token := "AKIAIOSFODNN7EXAMPLE"
	padding := strings.Repeat("x", scanLimit+10)

	if !IsSensitive(token + "\n" + padding) {
		t.Fatal("token within scan window should be sensitive")
	}
	if IsSensitive(padding + "\n" + token) {
		t.Fatal("token past scan window should not be sensitive")
	}
}

func TestIsSensitive_boundedTime(t *testing.T) {
	t.Parallel()
	size := 64 * 1024
	// Run cases serially: parallel -race scans contend and inflate wall time.
	for _, unit := range []string{"sk-", "sk-a", "mysql ", "curl ", "http ", "sshpass "} {
		t.Run(unit, func(t *testing.T) {
			text := strings.Repeat(unit, size/len(unit)+1)[:size]
			start := time.Now()
			_ = IsSensitive(text)
			// ~200ms without race; ~2-3s with -race. 10s leaves CI headroom.
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Fatalf("IsSensitive took %v on hostile %q input", elapsed, unit)
			}
		})
	}
}
