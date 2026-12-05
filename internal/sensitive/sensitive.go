// Package sensitive detects known secret shapes in clipboard text.
// False positive -> short TTL deletes real data. Match concrete shapes only.
package sensitive

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode"
)

const scanLimit = 64 << 10

// IsSensitive reports whether text contains a known secret shape.
// Scans only the first 64 KiB. Oversized clips are not sensitive solely due to size.
func IsSensitive(text string) bool {
	if text == "" {
		return false
	}
	if len(text) > scanLimit {
		text = text[:scanLimit]
	}
	text = strings.TrimSpace(text)
	if len(text) < 8 {
		return false
	}
	if hasVendorToken(text) || hasSKKey(text) || privateKeyRe.MatchString(text) {
		return true
	}
	if credURLRe.MatchString(text) || bareCredRe.MatchString(text) {
		return true
	}
	if hasJWT(text) || hasLabelledSecret(text) {
		return true
	}
	if hasAuthHeader(text) || hasCLIPassword(text) {
		return true
	}
	if hasTOTPSeed(text) || hasCardNumber(text) {
		return true
	}
	return false
}

func hasVendorToken(text string) bool {
	for _, re := range vendorRes {
		for _, loc := range re.FindAllStringIndex(text, -1) {
			if !leftBound(text, loc[0], boundIdent) || !rightBound(text, loc[1], boundAlnum) {
				continue
			}
			match := text[loc[0]:loc[1]]
			// AWS key ids must contain a digit in the 16-char body.
			if len(match) == 20 && (strings.HasPrefix(match, "AKIA") || strings.HasPrefix(match, "ASIA") ||
				strings.HasPrefix(match, "ABIA") || strings.HasPrefix(match, "ACCA")) {
				if !hasDigit(match[4:]) {
					continue
				}
			}
			return true
		}
	}
	return false
}

func hasSKKey(text string) bool {
	for _, loc := range skCandidateRe.FindAllStringIndex(text, -1) {
		if !leftBound(text, loc[0], boundIdent) {
			continue
		}
		body := text[loc[0]+3 : loc[1]]
		if len(body) > skMaxToken {
			continue
		}
		for range 3 {
			head, rest, ok := strings.Cut(body, "-")
			if !ok || len(head) < 1 || len(head) > 12 || !isAlnumString(head) || len(rest) < 32 {
				break
			}
			body = rest
		}
		if hasDigit(body) && hasLetter(body) && skRunRe.MatchString(body) {
			return true
		}
	}
	return false
}

func hasJWT(text string) bool {
	for _, loc := range jwtRe.FindAllStringIndex(text, -1) {
		if !leftBound(text, loc[0], boundIdent) {
			continue
		}
		if isJOSEHeader(text[loc[0]:loc[1]]) {
			return true
		}
	}
	return false
}

func isJOSEHeader(segment string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return false
	}
	trimmed := strings.TrimLeft(string(raw), " \t\r\n")
	return strings.HasPrefix(trimmed, "{") && (strings.Contains(trimmed, `"alg"`) || strings.Contains(trimmed, `"enc"`))
}

func hasLabelledSecret(text string) bool {
	for _, m := range labelRe.FindAllStringSubmatchIndex(text, -1) {
		keyStart := m[0]
		floor := max(0, keyStart-64)
		for keyStart > floor && isIdentChar(text[keyStart-1]) {
			keyStart--
		}
		before := byte('\n')
		if keyStart > 0 {
			before = text[keyStart-1]
		}
		sep := text[m[2]:m[3]]
		if sep == "=" {
			if before == '?' || before == '&' {
				continue
			}
		} else if before != '"' && before != '\'' {
			lineStart := strings.LastIndexByte(text[:keyStart], '\n') + 1
			lead := text[lineStart:keyStart]
			if !onlyLineLead(lead) {
				continue
			}
		}
		value := text[m[4]:m[5]]
		if plausibleValue(value) {
			return true
		}
	}
	return false
}

func hasAuthHeader(text string) bool {
	for _, re := range []*regexp.Regexp{authHeaderRe, bearerRe} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			start := m[0]
			if re == bearerRe && !leftBound(text, start, boundIdent) {
				continue
			}
			if re == authHeaderRe && start > 0 && isIdentChar(text[start-1]) {
				continue
			}
			value := text[m[2]:m[3]]
			if plausibleValue(value) {
				return true
			}
		}
	}
	return false
}

func hasCLIPassword(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if len(line) > cliMaxLine {
			continue
		}
		for _, re := range []*regexp.Regexp{cliDashPRe, sshpassPRe} {
			for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
				if !leftBound(line, m[0], boundIdent) {
					continue
				}
				if plausibleValue(line[m[2]:m[3]]) {
					return true
				}
			}
		}
		for _, m := range cliUserPassRe.FindAllStringSubmatchIndex(line, -1) {
			if !leftBound(line, m[0], boundIdent) {
				continue
			}
			user, secret := line[m[2]:m[3]], line[m[4]:m[5]]
			if !valueBadLead[user[0]] && !valueBadLead[secret[0]] {
				return true
			}
		}
	}
	for _, m := range netrcRe.FindAllStringSubmatchIndex(text, -1) {
		if plausibleValue(text[m[2]:m[3]]) {
			return true
		}
	}
	return false
}

func hasTOTPSeed(text string) bool {
	if otpauthRe.MatchString(text) {
		return true
	}
	for _, m := range totpLabelRe.FindAllStringSubmatchIndex(text, -1) {
		if !leftBound(text, m[0], boundIdent) {
			continue
		}
		end := m[1]
		if end < len(text) && isAlnum(text[end]) {
			continue
		}
		seed := text[m[2]:m[3]]
		for _, ch := range seed {
			if ch >= '2' && ch <= '7' {
				return true
			}
		}
	}
	return false
}

func hasCardNumber(text string) bool {
	for _, m := range cardRe.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		if start > 0 {
			prev := text[start-1]
			if isIdentChar(prev) {
				continue
			}
			// reject digit-separator continuation from a longer digit run
			if start >= 2 && isDigit(text[start-2]) && (prev == ' ' || prev == '-') {
				continue
			}
		}
		if end < len(text) {
			next := text[end]
			if isAlnum(next) {
				continue
			}
			if (next == ' ' || next == '-') && end+1 < len(text) && isDigit(text[end+1]) {
				continue
			}
		}
		raw := text[start:end]
		if strings.Contains(raw, " ") && strings.Contains(raw, "-") {
			continue
		}
		digits := strings.Map(func(r rune) rune {
			if r == ' ' || r == '-' {
				return -1
			}
			return r
		}, raw)
		n := len(digits)
		if n >= 13 && n <= 19 && luhnOK(digits) && issuerOK(digits) {
			return true
		}
	}
	return false
}

func luhnOK(digits string) bool {
	total := 0
	for i := range len(digits) {
		ch := digits[len(digits)-1-i]
		value := int(ch - '0')
		if i&1 != 0 {
			value *= 2
			if value > 9 {
				value -= 9
			}
		}
		total += value
	}
	return total%10 == 0
}

func issuerOK(digits string) bool {
	n := len(digits)
	p2 := atoiN(digits, 2)
	p3 := atoiN(digits, 3)
	p4 := atoiN(digits, 4)
	switch {
	case digits[0] == '4':
		return n == 16 || n == 19
	case (p2 >= 51 && p2 <= 55) || (p4 >= 2221 && p4 <= 2720):
		return n == 16
	case p2 == 34 || p2 == 37:
		return n == 15
	case p4 == 6011 || p2 == 65 || (p3 >= 644 && p3 <= 649):
		return n == 16 || n == 19
	case (p4 >= 3528 && p4 <= 3589) || p2 == 62:
		return n >= 16 && n <= 19
	case p2 == 36 || p2 == 38 || p2 == 39 || (p3 >= 300 && p3 <= 305):
		return n == 14
	}
	return false
}

func atoiN(s string, n int) int {
	if len(s) < n {
		return 0
	}
	v := 0
	for i := range n {
		v = v*10 + int(s[i]-'0')
	}
	return v
}

func plausibleValue(value string) bool {
	value = strings.TrimRight(value, ".)]}>")
	if len(value) < 8 || valueBadLead[value[0]] {
		return false
	}
	if strings.Contains(value, "://") || strings.Contains(value, "{{") || strings.Contains(value, "${") {
		return false
	}
	if strings.ContainsAny(value, "()[]") || dottedNameRe.MatchString(value) || atNameRe.MatchString(value) {
		return false
	}
	lowered := strings.ToLower(value)
	for _, word := range placeholderWords {
		if strings.Contains(lowered, word) {
			return false
		}
	}
	core := strings.ReplaceAll(strings.ReplaceAll(value, "_", ""), "-", "")
	var hasLower, hasUpper, hasDigit, hasOther bool
	for _, ch := range core {
		switch {
		case ch >= 'a' && ch <= 'z':
			hasLower = true
		case ch >= 'A' && ch <= 'Z':
			hasUpper = true
		case ch >= '0' && ch <= '9':
			hasDigit = true
		default:
			hasOther = true
		}
	}
	classes := 0
	for _, ok := range []bool{hasLower, hasUpper, hasDigit, hasOther} {
		if ok {
			classes++
		}
	}
	return classes >= 2
}

type boundKind int

const (
	boundIdent boundKind = iota // A-Za-z0-9_
	boundAlnum                  // A-Za-z0-9
)

func leftBound(text string, start int, kind boundKind) bool {
	if start == 0 {
		return true
	}
	c := text[start-1]
	if kind == boundIdent {
		return !isIdentChar(c)
	}
	return !isAlnum(c)
}

func rightBound(text string, end int, kind boundKind) bool {
	if end >= len(text) {
		return true
	}
	c := text[end]
	if kind == boundIdent {
		return !isIdentChar(c)
	}
	return !isAlnum(c)
}

func isIdentChar(c byte) bool {
	return isAlnum(c) || c == '_'
}

func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isAlnumString(s string) bool {
	for i := range len(s) {
		if !isAlnum(s[i]) {
			return false
		}
	}
	return true
}

func hasDigit(s string) bool {
	for i := range len(s) {
		if isDigit(s[i]) {
			return true
		}
	}
	return false
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func onlyLineLead(s string) bool {
	for i := range len(s) {
		c := s[i]
		if c != ' ' && c != '\t' && c != '"' && c != '\'' && c != '{' && c != ',' && c != '[' && c != '-' {
			return false
		}
	}
	return true
}
