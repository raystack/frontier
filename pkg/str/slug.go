package str

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type SlugifyOptions struct {
	KeepHyphen bool
	KeepColon  bool
	KeepHash   bool
}

func Slugify(str string, options SlugifyOptions) string {
	str = strings.ToLower(str)
	str = strings.ReplaceAll(str, " ", "_")
	if !options.KeepHyphen {
		str = strings.ReplaceAll(str, "-", "_")
	}
	if !options.KeepColon {
		str = strings.ReplaceAll(str, ":", "_")
	}
	if !options.KeepHash {
		str = strings.ReplaceAll(str, "#", "_")
	}
	return str
}

func GenerateSlug(name string) string {
	preProcessed := strings.ReplaceAll(strings.TrimSpace(strings.TrimSpace(name)), "_", "-")
	return strings.Join(
		strings.Split(preProcessed, " "),
		"-",
	)
}

// GenerateUserSlug as follows
// in case user email begins with a digit, 20230123@acme.org the returned user slug is `u2023123_acme_org`,
// otherwise removes all the non-alpha numeric characters from the provided email and returns an _ separated slug.
// For eg: "$john-doe@acme.org" returns "johndoe_acme_org".
// If the part before the @ has no alphanumeric characters, a hash of it is used instead.
// This is used in invitation service to create relations between user email and invitation.
func GenerateUserSlug(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) == 0 {
		return ""
	}
	i := strings.LastIndexByte(email, '@')
	if i == -1 {
		// not a valid email id
		return ""
	}
	// remove all the non-alphanumeric characters from local part
	regex := "[^a-zA-Z0-9]+"
	localPart := regexp.MustCompile(regex).ReplaceAllString(email[:i], "")
	if localPart == "" {
		// nothing is left of e.g. "_" or "用户", use a hash so that the slug stays unique to the email.
		// "__" keeps it apart from other slugs, as a domain can't start with a period.
		hash := sha256.Sum256([]byte(email[:i]))
		localPart = "u__" + hex.EncodeToString(hash[:8])
	}
	if unicode.IsDigit(rune(localPart[0])) {
		localPart = fmt.Sprintf("u%s", localPart)
	}

	// remove all the non-numeric characters except periods from the domain part
	regex = "[^a-zA-Z0-9.]+"
	domainPart := strings.ReplaceAll(regexp.MustCompile(regex).ReplaceAllString(email[i+1:], ""), ".", "_")

	return fmt.Sprintf("%s_%s", localPart, domainPart)
}
