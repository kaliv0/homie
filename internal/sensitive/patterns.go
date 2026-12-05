package sensitive

import "regexp"

const (
	skMaxToken = 256
	cliMaxLine = 1024
)

var (
	vendorRes = compileAll(
		// GitHub classic and fine-grained tokens.
		`gh[pousr]_[A-Za-z0-9]{12,}`,
		`github_pat_[A-Za-z0-9_]{16,}`,
		// AWS access key ids (digit check applied in hasVendorToken).
		`(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}`,
		// Stripe secret / restricted / webhook. Publishable pk_ is not a secret.
		`(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}`,
		`whsec_[A-Za-z0-9]{24,}`,
		// Slack.
		`xox[abopers]-[A-Za-z0-9-]{10,}`,
		`xapp-\d-[A-Z0-9]+-\d+-[a-z0-9]{20,}`,
		`hooks\.slack\.com/services/T[A-Z0-9]{6,}/B[A-Z0-9]{6,}/[A-Za-z0-9]{16,}`,
		// Google.
		`AIza[0-9A-Za-z_-]{15,}`,
		`ya29\.[0-9A-Za-z_-]{20,}`,
		`1//0[0-9A-Za-z_-]{30,}`,
		`GOCSPX-[0-9A-Za-z_-]{20,}`,
		// npm, PyPI, Hugging Face.
		`npm_[A-Za-z0-9]{16,}`,
		`pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{30,}`,
		`hf_[A-Za-z0-9]{30,}`,
		// Twilio, SendGrid, Azure AD.
		`SK[0-9a-f]{32}`,
		`AC[0-9a-f]{32}:[0-9a-f]{32}`,
		`SG\.[A-Za-z0-9_-]{16,32}\.[A-Za-z0-9_-]{32,64}`,
		`[A-Za-z0-9_.~-]{3}[78]Q~[A-Za-z0-9_.~-]{31,34}`,
		// DigitalOcean, GitLab, Shopify, Square, Linear, Figma, Docker Hub.
		`do[opr]_v1_[a-f0-9]{64}`,
		`glpat-[A-Za-z0-9_-]{20,}`,
		`shp(?:at|ss|ca|pa)_[a-fA-F0-9]{32}`,
		`sq0(?:atp|csp)-[A-Za-z0-9_-]{22,}`,
		`lin_api_[A-Za-z0-9]{32,}`,
		`figd_[A-Za-z0-9_-]{32,}`,
		`dckr_pat_[A-Za-z0-9_-]{20,}`,
		// Facebook, Telegram, Discord bot, Mailchimp.
		`EAACEdEose0cBA[A-Za-z0-9]{20,}`,
		`\d{8,10}:AA[A-Za-z0-9_-]{33}`,
		`[MN][A-Za-z0-9_-]{23,25}\.[A-Za-z0-9_-]{6}\.[A-Za-z0-9_-]{27,40}`,
		`[a-f0-9]{32}-us\d{1,2}`,
		// age identities.
		`AGE-SECRET-KEY-1[A-Z0-9]{58}`,
		// Discord webhooks.
		`discord(?:app)?\.com/api/webhooks/\d{16,20}/[A-Za-z0-9_-]{60,}`,
	)

	skCandidateRe = regexp.MustCompile(`sk-[A-Za-z0-9_-]{32,}`)
	skRunRe       = regexp.MustCompile(`[A-Za-z0-9]{16}`)

	privateKeyRe = regexp.MustCompile(
		`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|PuTTY-User-Key-File-\d`)

	credURLRe = regexp.MustCompile(
		`(?:^|[^A-Za-z0-9])[A-Za-z][A-Za-z0-9+.-]{1,31}://` +
			`[^\s/:@]{0,128}:[^\s/@]{1,256}@[^\s/@]+`)

	bareCredRe = regexp.MustCompile(
		`\A[A-Za-z0-9._-]{1,64}:[^\s@/]{6,}@` +
			`(?:(?:\d{1,3}\.){3}\d{1,3}|localhost)` +
			`(?::\d{1,5})?(?:/\S*)?\z`)

	jwtRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}`)

	labelRe = regexp.MustCompile(`(?i)` +
		`(?:password|passwd|passphrase|passcode|pwd|secret|token|apikey|` +
		`(?:api|private|access|account|secret|app|signing|encryption|` +
		`master|auth)[_-]?key|` +
		`(?:[A-Za-z0-9][_-])pass)` +
		`["']?[ \t]*([=:])[ \t]*["']?([^\s"';,]{8,})`)

	authHeaderRe = regexp.MustCompile(`(?i)` +
		`(?:proxy-)?authorization["']?[ \t]*:[ \t]*["']?` +
		`(?:(?:bearer|basic|digest|token|negotiate|hmac|oauth|apikey|api-key)` +
		`[ \t]+)?([^\s"',]{8,})`)

	bearerRe = regexp.MustCompile(`(?i)Bearer[ \t]+([^\s"',]{8,})`)

	otpauthRe = regexp.MustCompile(`(?i)otpauth://[ht]otp/`)

	totpLabelRe = regexp.MustCompile(
		`(?i)(?:(?:totp|otp|mfa|2fa)?[_-]?secret)["']?[ \t]*` +
			`[:=][ \t]*["']?((?:[A-Z2-7]{4}[ -]){3,}[A-Z2-7]{4,}|[A-Z2-7]{16,})`)

	cliDashPRe = regexp.MustCompile(
		`(?:mysql|mysqldump|mysqladmin|mariadb|sshpass)\b` +
			`[^\n]{0,300}?[ \t]-p([^\s"']{6,})`)

	sshpassPRe = regexp.MustCompile(
		`sshpass\b[^\n]{0,300}?[ \t]-p[ \t]+["']?([^\s"']{4,})`)

	cliUserPassRe = regexp.MustCompile(
		`(?:curl|wget|http|https)\b[^\n]{0,300}?[ \t]` +
			`(?:-u|--user|-a|--auth)[ \t=]+["']?([^\s:"']{1,64}):([^\s"']{4,})`)

	netrcRe = regexp.MustCompile(
		`(?m)^[ \t]*machine\s+\S+\s+(?:login\s+\S+\s+)?password[ \t]+(\S{6,})`)

	cardRe = regexp.MustCompile(`(\d(?:[ -]?\d){12,18})`)

	dottedNameRe = regexp.MustCompile(`\A[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)+\z`)
	atNameRe     = regexp.MustCompile(`\A@[A-Za-z_][\w-]*\z`)
)

var placeholderWords = []string{
	"your", "example", "changeme", "change_me", "change-me", "replace",
	"placeholder", "redacted", "dummy", "sample", "insert", "xxxx",
	"****", "todo", "here",
}

var valueBadLead = map[byte]bool{
	'$': true, '<': true, '{': true, '[': true, '%': true,
	'(': true, '~': true, '/': true, '=': true, '*': true, '.': true,
}

func compileAll(patterns ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = regexp.MustCompile(p)
	}
	return out
}
