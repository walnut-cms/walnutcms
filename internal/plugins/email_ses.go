package plugins

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
)

type sesEmailClient interface {
	SendEmail(context.Context, *sesv2.SendEmailInput, ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
}

type sesSender struct {
	client sesEmailClient
}

func newSESSender(ctx context.Context, config GlobalConfig) (emailSender, error) {
	awsConfig, err := awsconfig.LoadDefaultConfig(
		ctx,
		awsconfig.WithRegion(publicSetting(config, "region")),
		awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				secretSetting(config, "access_key_id"), secretSetting(config, "secret_access_key"), "",
			),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("configure Amazon SES client: %w", err)
	}
	return &sesSender{client: sesv2.NewFromConfig(awsConfig)}, nil
}

func (s *sesSender) send(ctx context.Context, email outgoingEmail) error {
	input := &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(email.from.String()),
		Destination: &types.Destination{
			ToAddresses:  email.to,
			CcAddresses:  email.cc,
			BccAddresses: email.bcc,
		},
		Content: &types.EmailContent{
			Simple: &types.Message{
				Subject: &types.Content{
					Charset: aws.String("UTF-8"),
					Data:    aws.String(email.subject),
				},
				Body: &types.Body{
					Html: &types.Content{
						Charset: aws.String("UTF-8"),
						Data:    aws.String(email.html),
					},
				},
			},
		},
	}
	if email.replyTo != "" {
		input.ReplyToAddresses = []string{email.replyTo}
	}

	if _, err := s.client.SendEmail(ctx, input); err != nil {
		// The SDK's own text wraps the reason in request details that mean
		// nothing to the person who reads it in the dashboard.
		var refusal interface {
			error
			ErrorCode() string
			ErrorMessage() string
		}
		if errors.As(err, &refusal) && refusal.ErrorMessage() != "" {
			return fmt.Errorf("send email through Amazon SES: %s: %s", refusal.ErrorCode(), refusal.ErrorMessage())
		}
		return fmt.Errorf("send email through Amazon SES: %w", err)
	}
	return nil
}
