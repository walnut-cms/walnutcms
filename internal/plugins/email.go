package plugins

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

const (
	EmailProviderSES    = "aws_ses"
	EmailProviderResend = "resend"
)

// emailProvider describes one service the email plugin can send through. The
// sender address and name are shared by all providers.
type emailProvider struct {
	publicFields []string
	secretFields []string
	newSender    func(context.Context, GlobalConfig) (emailSender, error)
}

type emailSender interface {
	send(context.Context, outgoingEmail) error
}

type outgoingEmail struct {
	id      string
	from    mail.Address
	replyTo string
	to      []string
	cc      []string
	bcc     []string
	subject string
	html    string
}

var emailProviders = map[string]emailProvider{
	EmailProviderSES: {
		publicFields: []string{"region"},
		secretFields: []string{"access_key_id", "secret_access_key"},
		newSender:    newSESSender,
	},
	EmailProviderResend: {
		secretFields: []string{"resend_api_key"},
		newSender:    newResendSender,
	},
}

// EmailPlugin publishes its started configuration as one immutable snapshot so
// Stop or a restart never invalidates a send that is already in flight.
type EmailPlugin struct {
	active atomic.Pointer[emailRuntimeConfig]
}

type emailRuntimeConfig struct {
	sender  emailSender
	from    mail.Address
	replyTo string
}

func NewEmailPlugin() *EmailPlugin {
	return &EmailPlugin{}
}

func (p *EmailPlugin) Descriptor() Descriptor {
	return Descriptor{
		ID:           EmailPluginID,
		Name:         "Email",
		Description:  "Account emails and form emails through Amazon SES or Resend.",
		Kind:         "builtin",
		Source:       "core",
		Version:      "1.2.0",
		Capabilities: []string{"email.send"},
	}
}

func (p *EmailPlugin) Start(ctx context.Context, config GlobalConfig) error {
	runtime, err := p.newRuntime(ctx, config)
	if err != nil {
		return err
	}
	p.active.Store(runtime)
	return nil
}

func (p *EmailPlugin) newRuntime(ctx context.Context, config GlobalConfig) (*emailRuntimeConfig, error) {
	if status := p.ConfigStatus(config); !status.IsConfigured {
		return nil, &ConfigError{Missing: status.Missing}
	}
	if err := p.ValidateConfig(config); err != nil {
		return nil, err
	}

	sender, err := emailProviders[EmailProviderOf(config.Public)].newSender(ctx, config)
	if err != nil {
		return nil, err
	}
	return &emailRuntimeConfig{
		sender: sender,
		from: mail.Address{
			Name:    publicSetting(config, "from_name"),
			Address: publicSetting(config, "from_email"),
		},
		replyTo: publicSetting(config, "reply_to_email"),
	}, nil
}

func (p *EmailPlugin) Stop(context.Context) error {
	p.active.Store(nil)
	return nil
}

func (p *EmailPlugin) ConfigStatus(config GlobalConfig) ConfigStatus {
	provider, ok := emailProviders[EmailProviderOf(config.Public)]
	if !ok {
		return ConfigStatus{Missing: []string{"provider"}}
	}

	missing := []string{}
	for _, field := range append(append([]string{}, provider.publicFields...), "from_email", "from_name") {
		if publicSetting(config, field) == "" {
			missing = append(missing, field)
		}
	}
	for _, field := range provider.secretFields {
		if secretSetting(config, field) == "" {
			missing = append(missing, field)
		}
	}
	return ConfigStatus{IsConfigured: len(missing) == 0, Missing: missing}
}

// ValidateConfig rejects values no provider would accept. Empty fields are
// allowed: ConfigStatus reports those.
func (p *EmailPlugin) ValidateConfig(config GlobalConfig) error {
	if _, ok := emailProviders[EmailProviderOf(config.Public)]; !ok {
		return &ConfigError{Reason: "provider must be aws_ses or resend"}
	}
	for _, field := range []string{"from_email", "reply_to_email"} {
		address := publicSetting(config, field)
		if address == "" {
			continue
		}
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address {
			return &ConfigError{Reason: field + " must be an email address, such as noreply@example.com"}
		}
	}
	if strings.ContainsFunc(publicSetting(config, "from_name"), unicode.IsControl) {
		return &ConfigError{Reason: "from_name must be a single line of text"}
	}
	return nil
}

func (p *EmailPlugin) Detail(config GlobalConfig) map[string]interface{} {
	detail := map[string]interface{}{
		"provider":       EmailProviderOf(config.Public),
		"from_email":     publicSetting(config, "from_email"),
		"from_name":      publicSetting(config, "from_name"),
		"reply_to_email": publicSetting(config, "reply_to_email"),
	}
	for _, provider := range emailProviders {
		for _, field := range provider.publicFields {
			detail[field] = publicSetting(config, field)
		}
		for _, field := range provider.secretFields {
			detail[field+"_configured"] = secretSetting(config, field) != ""
		}
	}
	return detail
}

func (p *EmailPlugin) Send(ctx context.Context, message EmailMessage) error {
	config := p.active.Load()
	if config == nil {
		return ErrUnavailable
	}

	if message.FromName != "" {
		renamed := *config
		renamed.from.Name = message.FromName
		config = &renamed
	}
	return config.send(ctx, message)
}

func (c *emailRuntimeConfig) send(ctx context.Context, message EmailMessage) error {
	email := outgoingEmail{
		id: message.ID, from: c.from, replyTo: c.replyTo, subject: message.Subject, html: message.HTML,
	}
	if message.ReplyTo != "" {
		email.replyTo = message.ReplyTo
	}
	for _, list := range []struct {
		source []string
		target *[]string
	}{{message.To, &email.to}, {message.Cc, &email.cc}, {message.Bcc, &email.bcc}} {
		for _, address := range list.source {
			recipient, err := mail.ParseAddress(strings.TrimSpace(address))
			if err != nil {
				return fmt.Errorf("invalid recipient email: %w", err)
			}
			*list.target = append(*list.target, recipient.Address)
		}
	}
	if len(email.to) == 0 {
		return errors.New("email has no recipient")
	}
	return c.sender.send(ctx, email)
}

// EmailProviderOf returns the provider the settings select. Settings saved
// before Resend was supported name none and mean Amazon SES.
func EmailProviderOf(public map[string]interface{}) string {
	if provider := strings.TrimSpace(valueconv.String(public["provider"])); provider != "" {
		return provider
	}
	return EmailProviderSES
}

func publicSetting(config GlobalConfig, key string) string {
	return strings.TrimSpace(valueconv.String(config.Public[key]))
}

func secretSetting(config GlobalConfig, key string) string {
	return strings.TrimSpace(config.Secrets[key])
}
