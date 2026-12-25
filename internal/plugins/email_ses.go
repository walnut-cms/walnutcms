package plugins

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

type sesEmailClient interface {
	SendEmail(context.Context, *sesv2.SendEmailInput, ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

// SESPlugin publishes its started configuration as one immutable snapshot so
// Stop or a restart never invalidates a send that is already in flight.
type SESPlugin struct {
	active atomic.Pointer[sesRuntimeConfig]
}

type sesRuntimeConfig struct {
	client       sesEmailClient
	fromEmail    string
	fromName     string
	replyToEmail string
}

func NewSESPlugin() *SESPlugin {
	return &SESPlugin{}
}

func (p *SESPlugin) Descriptor() Descriptor {
	return Descriptor{
		ID:           EmailPluginID,
		Name:         "Email",
		Description:  "Global transactional email delivery powered by Amazon SES.",
		Kind:         "builtin",
		Source:       "core",
		Version:      "1.0.0",
		Capabilities: []string{"email.send"},
	}
}

func (p *SESPlugin) Start(ctx context.Context, config GlobalConfig) error {
	status := p.ConfigStatus(config)
	if !status.IsConfigured {
		return fmt.Errorf("%w: %s", ErrNotConfigured, strings.Join(status.Missing, ", "))
	}

	region := strings.TrimSpace(valueconv.String(config.Public["region"]))
	fromEmail := strings.TrimSpace(valueconv.String(config.Public["from_email"]))
	fromName := strings.TrimSpace(valueconv.String(config.Public["from_name"]))
	replyToEmail := strings.TrimSpace(valueconv.String(config.Public["reply_to_email"]))
	accessKeyID := strings.TrimSpace(config.Secrets["access_key_id"])
	secretAccessKey := strings.TrimSpace(config.Secrets["secret_access_key"])

	parsedFrom, err := mail.ParseAddress(fromEmail)
	if err != nil || parsedFrom.Address != fromEmail {
		return fmt.Errorf("%w: invalid from_email", ErrNotConfigured)
	}
	if replyToEmail != "" {
		parsedReplyTo, parseErr := mail.ParseAddress(replyToEmail)
		if parseErr != nil || parsedReplyTo.Address != replyToEmail {
			return fmt.Errorf("%w: invalid reply_to_email", ErrNotConfigured)
		}
	}

	awsConfig, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, ""),
		),
	)
	if err != nil {
		return fmt.Errorf("configure Amazon SES client: %w", err)
	}

	p.active.Store(&sesRuntimeConfig{
		client:       sesv2.NewFromConfig(awsConfig),
		fromEmail:    fromEmail,
		fromName:     fromName,
		replyToEmail: replyToEmail,
	})
	return nil
}

func (p *SESPlugin) Stop(context.Context) error {
	p.active.Store(nil)
	return nil
}

func (p *SESPlugin) ConfigStatus(config GlobalConfig) ConfigStatus {
	missing := make([]string, 0, 5)
	if strings.TrimSpace(valueconv.String(config.Public["region"])) == "" {
		missing = append(missing, "region")
	}
	if strings.TrimSpace(valueconv.String(config.Public["from_email"])) == "" {
		missing = append(missing, "from_email")
	}
	if strings.TrimSpace(valueconv.String(config.Public["from_name"])) == "" {
		missing = append(missing, "from_name")
	}
	if strings.TrimSpace(config.Secrets["access_key_id"]) == "" {
		missing = append(missing, "access_key_id")
	}
	if strings.TrimSpace(config.Secrets["secret_access_key"]) == "" {
		missing = append(missing, "secret_access_key")
	}

	return ConfigStatus{
		IsConfigured: len(missing) == 0,
		Missing:      missing,
	}
}

func (p *SESPlugin) Detail(config GlobalConfig) map[string]interface{} {
	return map[string]interface{}{
		"region":                       strings.TrimSpace(valueconv.String(config.Public["region"])),
		"from_email":                   strings.TrimSpace(valueconv.String(config.Public["from_email"])),
		"from_name":                    strings.TrimSpace(valueconv.String(config.Public["from_name"])),
		"reply_to_email":               strings.TrimSpace(valueconv.String(config.Public["reply_to_email"])),
		"access_key_id_configured":     strings.TrimSpace(config.Secrets["access_key_id"]) != "",
		"secret_access_key_configured": strings.TrimSpace(config.Secrets["secret_access_key"]) != "",
	}
}

func (p *SESPlugin) Send(ctx context.Context, message EmailMessage) error {
	config := p.active.Load()
	if config == nil {
		return ErrUnavailable
	}

	recipient, err := mail.ParseAddress(strings.TrimSpace(message.To))
	if err != nil {
		return fmt.Errorf("invalid recipient email: %w", err)
	}

	input := &sesv2.SendEmailInput{
		FromEmailAddress: aws.String((&mail.Address{
			Name:    config.fromName,
			Address: config.fromEmail,
		}).String()),
		Destination: &types.Destination{
			ToAddresses: []string{recipient.Address},
		},
		Content: &types.EmailContent{
			Simple: &types.Message{
				Subject: &types.Content{
					Charset: aws.String("UTF-8"),
					Data:    aws.String(message.Subject),
				},
				Body: &types.Body{
					Html: &types.Content{
						Charset: aws.String("UTF-8"),
						Data:    aws.String(message.HTML),
					},
				},
			},
		},
	}
	if config.replyToEmail != "" {
		input.ReplyToAddresses = []string{config.replyToEmail}
	}

	if _, err := config.client.SendEmail(ctx, input); err != nil {
		return fmt.Errorf("send email through Amazon SES: %w", err)
	}
	return nil
}
