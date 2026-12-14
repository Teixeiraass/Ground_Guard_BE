package mailer

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPasswordResetEmailRendersBrandAndLink(t *testing.T) {
	link := "https://api.example.com/api/v1/reset-password?token=abc&x=1"
	body, err := renderEmail(withLink(passwordResetEmailData, link))
	require.NoError(t, err)

	require.Contains(t, body, "Redefinir sua senha")
	require.Contains(t, body, "Criar senha nova")
	require.Contains(t, body, "#173518")
	// html/template escapes the & in the query string inside href and text.
	require.Contains(t, body, "token=abc&amp;x=1")
	require.Contains(t, body, "\U0001F511")
	require.NotContains(t, body, "{{")
}

func TestVerificationEmailRendersOwnCopy(t *testing.T) {
	body, err := renderEmail(withLink(verificationEmailData, "https://x/verify?token=t"))
	require.NoError(t, err)
	require.Contains(t, body, "Confirme seu email")
	require.Contains(t, body, "24 horas")
	require.False(t, strings.Contains(body, "Redefinir"))
}

func TestWithLinkDoesNotMutateBase(t *testing.T) {
	_ = withLink(passwordResetEmailData, "https://a")
	_, has := passwordResetEmailData["Link"]
	require.False(t, has)
}

func TestLinkWithScriptSchemeIsNeutralized(t *testing.T) {
	body, err := renderEmail(withLink(passwordResetEmailData, "javascript:alert(1)"))
	require.NoError(t, err)
	require.NotContains(t, body, `href="javascript:`)
}

func TestAccountExistsEmailHasNoActionLink(t *testing.T) {
	body, err := renderEmail(accountExistsEmailData)
	require.NoError(t, err)

	require.Contains(t, body, "Você já tem uma conta")
	require.NotContains(t, body, "<a href", "whoever triggered this email must get nothing clickable")
	require.NotContains(t, body, "{{")
}
