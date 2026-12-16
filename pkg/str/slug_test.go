package str

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGenerateUserSlug(t *testing.T) {
	tests := []struct {
		name  string
		email string
		want  string
	}{
		{name: "empty email", email: "", want: ""},
		{name: "no @", email: "john", want: ""},
		{name: "removes special characters", email: "$john-doe@acme.org", want: "johndoe_acme_org"},
		{name: "prefixes a leading digit", email: "20230123@acme.org", want: "u20230123_acme_org"},
		{name: "only symbols before the @", email: "_@acme.org", want: "u__d2e2adf7177b7a8a_acme_org"},
		{name: "nothing before the @", email: "@acme.org", want: "u__e3b0c44298fc1c14_acme_org"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, GenerateUserSlug(tt.email))
		})
	}

	t.Run("hashed slug can't be produced by another email", func(t *testing.T) {
		slug := GenerateUserSlug("_@acme.org")
		assert.NotEqual(t, slug, GenerateUserSlug("ud2e2adf7177b7a8a@acme.org"))
		assert.NotEqual(t, slug, GenerateUserSlug("u__d2e2adf7177b7a8a@acme.org"))
		assert.NotEqual(t, slug, GenerateUserSlug("u@d2e2adf7177b7a8a.acme.org"))
	})

	t.Run("different non-ASCII emails get different slugs", func(t *testing.T) {
		assert.NotEqual(t, GenerateUserSlug("用户@acme.org"), GenerateUserSlug("管理@acme.org"))
	})
}
