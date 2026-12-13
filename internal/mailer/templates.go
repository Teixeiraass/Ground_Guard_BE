package mailer

// Email layout in the app's palette. Table-based and fully inline-styled
// because Gmail/Outlook strip <style> blocks and most modern CSS. No remote
// images: many clients block them by default, so the brand mark is drawn
// with HTML/CSS and an emoji.
//
// Palette: primary #173518, mint #C7ECC2, background #FAFAF4,
// surface #EEEEE9, outline #737970, ink #1A1C19.

const emailLayoutHeader = `<!DOCTYPE html>
<html lang="pt-BR">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="color-scheme" content="light">
  <meta name="supported-color-schemes" content="light">
  <title>Ground Guard</title>
</head>
<body style="margin:0;padding:0;background-color:#FAFAF4;-webkit-text-size-adjust:100%;">
  <div style="display:none;max-height:0;overflow:hidden;opacity:0;color:transparent;">{{.Preheader}}</div>
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color:#FAFAF4;">
    <tr>
      <td align="center" style="padding:32px 16px;">
        <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;">
          <tr>
            <td style="padding:0 4px 20px 4px;">
              <table role="presentation" cellpadding="0" cellspacing="0">
                <tr>
                  <td style="width:40px;height:40px;background-color:#173518;border-radius:12px;text-align:center;vertical-align:middle;font-size:20px;line-height:40px;">&#127793;</td>
                  <td style="padding-left:12px;font-family:'Segoe UI',Helvetica,Arial,sans-serif;font-size:19px;font-weight:700;color:#173518;letter-spacing:-0.2px;">Ground Guard</td>
                </tr>
              </table>
            </td>
          </tr>
          <tr>
            <td style="background-color:#FFFFFF;border-radius:24px;border:1px solid #EEEEE9;overflow:hidden;">
              <table role="presentation" width="100%" cellpadding="0" cellspacing="0">
                <tr>
                  <td style="height:6px;background-color:#C7ECC2;font-size:0;line-height:0;">&nbsp;</td>
                </tr>
                <tr>
                  <td style="padding:36px 32px 32px 32px;font-family:'Segoe UI',Helvetica,Arial,sans-serif;color:#1A1C19;font-size:15px;line-height:1.6;">
`

const emailLayoutFooter = `
                  </td>
                </tr>
              </table>
            </td>
          </tr>
          <tr>
            <td style="padding:24px 8px 0 8px;font-family:'Segoe UI',Helvetica,Arial,sans-serif;color:#737970;font-size:12px;line-height:1.6;text-align:center;">
              {{.FooterNote}}<br>
              <span style="color:#98A096;">Ground Guard &middot; Irrigação inteligente para o seu jardim</span>
            </td>
          </tr>
        </table>
      </td>
    </tr>
  </table>
</body>
</html>
`

// emailBody is the shared card content: icon badge, title, text and, when
// the email has an action, a pill button and the link fallback. Fields come
// from the template data.
const emailBody = `
<table role="presentation" cellpadding="0" cellspacing="0">
  <tr>
    <td style="width:56px;height:56px;background-color:#C7ECC2;border-radius:18px;text-align:center;vertical-align:middle;font-size:26px;line-height:56px;">{{.Icon}}</td>
  </tr>
</table>
<h1 style="margin:24px 0 8px 0;font-size:24px;line-height:1.25;font-weight:800;color:#173518;">{{.Title}}</h1>
<p style="margin:0 0 28px 0;color:#424840;">{{.Intro}}</p>
{{if .Link}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0">
  <tr>
    <td align="center">
      <a href="{{.Link}}" target="_blank" style="display:inline-block;background-color:#173518;color:#FFFFFF;text-decoration:none;padding:16px 36px;border-radius:999px;font-weight:700;font-size:16px;">{{.Button}}</a>
    </td>
  </tr>
</table>
{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin-top:28px;">
  <tr>
    <td style="background-color:#FAFAF4;border-radius:14px;padding:14px 16px;font-size:13px;color:#737970;">
      {{if .Link}}&#9201;&#65039; {{end}}{{.Expiry}}
    </td>
  </tr>
</table>
{{if .Link}}<p style="margin:24px 0 0 0;font-size:12px;color:#98A096;line-height:1.5;">
  O botão não funcionou? Copie e cole este link no navegador:<br>
  <a href="{{.Link}}" style="color:#173518;word-break:break-all;">{{.Link}}</a>
</p>{{end}}
`

const emailTemplate = emailLayoutHeader + emailBody + emailLayoutFooter

var verificationEmailData = map[string]string{
	"Preheader":  "Falta só um passo para ativar sua conta no Ground Guard.",
	"Icon":       "\u2709\ufe0f",
	"Title":      "Confirme seu email",
	"Intro":      "Que bom ter você no Ground Guard! Confirme seu email para proteger sua conta e receber alertas importantes do seu jardim.",
	"Button":     "Confirmar meu email",
	"Expiry":     "Este link vale por 24 horas.",
	"FooterNote": "Você recebeu este email porque criou uma conta no Ground Guard. Se não foi você, pode ignorá-lo.",
}

var passwordResetEmailData = map[string]string{
	"Preheader":  "Use o link para criar uma senha nova. Ele vale por 1 hora.",
	"Icon":       "\U0001F511",
	"Title":      "Redefinir sua senha",
	"Intro":      "Recebemos um pedido para redefinir a senha da sua conta. Toque no botão abaixo para criar uma senha nova.",
	"Button":     "Criar senha nova",
	"Expiry":     "Este link vale por 1 hora e só pode ser usado uma vez.",
	"FooterNote": "Não pediu isso? Ignore este email: sua senha continua a mesma.",
}

// No link on purpose: this email is triggered by whoever typed the address
// in the signup form, so it must not carry anything actionable for them.
var accountExistsEmailData = map[string]string{
	"Preheader":  "Alguém tentou criar uma conta com este email.",
	"Icon":       "\U0001F512",
	"Title":      "Você já tem uma conta",
	"Intro":      "Recebemos um pedido de cadastro no Ground Guard com este email, mas ele já está em uso. Se foi você, é só entrar no app. Se esqueceu a senha, toque em \"Esqueci minha senha\" na tela de login.",
	"Expiry":     "Nenhuma alteração foi feita na sua conta.",
	"FooterNote": "Se não foi você, pode ignorar este email: ninguém teve acesso à sua conta.",
}
