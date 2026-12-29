package plugins

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
)

type fakeSESClient struct {
	input *sesv2.SendEmailInput
	err   error
	calls int
}

func (f *fakeSESClient) SendEmail(
	_ context.Context,
	input *sesv2.SendEmailInput,
	_ ...func(*sesv2.Options),
) (*sesv2.SendEmailOutput, error) {
	f.calls++
	f.input = input
	if f.err != nil {
		return nil, f.err
	}
	return &sesv2.SendEmailOutput{MessageId: aws.String("message-1")}, nil
}

func completeSESConfig() GlobalConfig {
	return GlobalConfig{
		Public: map[string]interface{}{
			"region":         "us-east-1",
			"from_email":     "noreply@example.com",
			"from_name":      "WalnutCMS",
			"reply_to_email": "support@example.com",
		},
		Secrets: map[string]string{
			"access_key_id":     "AKIATEST",
			"secret_access_key": "test-secret",
		},
	}
}

func TestSESConfigStatusReportsAllMissingFields(t *testing.T) {
	status := NewEmailPlugin().ConfigStatus(GlobalConfig{
		Public:  map[string]interface{}{},
		Secrets: map[string]string{},
	})

	expected := []string{
		"region",
		"from_email",
		"from_name",
		"access_key_id",
		"secret_access_key",
	}
	if status.IsConfigured {
		t.Fatal("expected empty SES configuration to be incomplete")
	}
	if !reflect.DeepEqual(status.Missing, expected) {
		t.Fatalf("expected missing fields %v, got %v", expected, status.Missing)
	}
}

func TestSESStartBuildsClientWithoutSending(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	config := plugin.active.Load()
	if config == nil {
		t.Fatal("expected the email plugin to be started")
	}
	if sender, ok := config.sender.(*sesSender); !ok || sender.client == nil {
		t.Fatalf("expected settings without a provider to use Amazon SES, got %T", config.sender)
	}
}

func useSESClient(t *testing.T, plugin *EmailPlugin, client sesEmailClient) {
	t.Helper()
	config := plugin.active.Load()
	if config == nil {
		t.Fatal("SES plugin is not started")
	}
	next := *config
	next.sender = &sesSender{client: client}
	plugin.active.Store(&next)
}

func TestSESSendBuildsExpectedMessage(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	client := &fakeSESClient{}
	useSESClient(t, plugin, client)

	err := plugin.Send(context.Background(), EmailMessage{
		To:      []string{"editor@example.com"},
		Subject: "Welcome ✓",
		HTML:    "<p>Hello, editor.</p>",
	})
	if err != nil {
		t.Fatalf("send email: %v", err)
	}
	if client.calls != 1 || client.input == nil {
		t.Fatalf("expected one SES call, got %d", client.calls)
	}

	input := client.input
	from, err := mail.ParseAddress(aws.ToString(input.FromEmailAddress))
	if err != nil {
		t.Fatalf("parse from address: %v", err)
	}
	if from.Name != "WalnutCMS" || from.Address != "noreply@example.com" {
		t.Fatalf("unexpected from address %#v", from)
	}
	if !reflect.DeepEqual(input.Destination.ToAddresses, []string{"editor@example.com"}) {
		t.Fatalf("unexpected recipients %v", input.Destination.ToAddresses)
	}
	if got := aws.ToString(input.Content.Simple.Subject.Data); got != "Welcome ✓" {
		t.Fatalf("unexpected subject %q", got)
	}
	if got := aws.ToString(input.Content.Simple.Subject.Charset); got != "UTF-8" {
		t.Fatalf("unexpected subject charset %q", got)
	}
	if got := aws.ToString(input.Content.Simple.Body.Html.Data); got != "<p>Hello, editor.</p>" {
		t.Fatalf("unexpected HTML body %q", got)
	}
	if got := aws.ToString(input.Content.Simple.Body.Html.Charset); got != "UTF-8" {
		t.Fatalf("unexpected HTML charset %q", got)
	}
	if !reflect.DeepEqual(input.ReplyToAddresses, []string{"support@example.com"}) {
		t.Fatalf("unexpected reply-to addresses %v", input.ReplyToAddresses)
	}
}

func TestSESSendRejectsInvalidRecipientBeforeCallingAWS(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	client := &fakeSESClient{}
	useSESClient(t, plugin, client)

	err := plugin.Send(context.Background(), EmailMessage{To: []string{"not-an-email"}})
	if err == nil || !strings.Contains(err.Error(), "invalid recipient email") {
		t.Fatalf("expected invalid recipient error, got %v", err)
	}
	if client.calls != 0 {
		t.Fatalf("expected no SES calls, got %d", client.calls)
	}
}

func TestSESSendWrapsProviderErrors(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	providerErr := errors.New("provider unavailable")
	useSESClient(t, plugin, &fakeSESClient{err: providerErr})

	err := plugin.Send(context.Background(), EmailMessage{
		To:      []string{"editor@example.com"},
		Subject: "Subject",
		HTML:    "<p>Body</p>",
	})
	if !errors.Is(err, providerErr) {
		t.Fatalf("expected wrapped provider error, got %v", err)
	}
	if !strings.Contains(err.Error(), "Amazon SES") {
		t.Fatalf("expected SES context, got %v", err)
	}
}

func TestSESSendReportsOnlyTheReasonOfARefusal(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	reason := "Email address is not verified."
	useSESClient(t, plugin, &fakeSESClient{err: fmt.Errorf(
		"operation error SESv2: SendEmail, https response error StatusCode: 400, RequestID: 1: %w",
		&types.MessageRejected{Message: &reason},
	)})

	err := plugin.Send(context.Background(), EmailMessage{
		To:      []string{"editor@example.com"},
		Subject: "Subject",
		HTML:    "<p>Body</p>",
	})
	want := "send email through Amazon SES: MessageRejected: Email address is not verified."
	if err == nil || err.Error() != want {
		t.Fatalf("expected %q, got %v", want, err)
	}
}

func TestSESStopMakesRuntimeUnavailable(t *testing.T) {
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), completeSESConfig()); err != nil {
		t.Fatalf("start SES plugin: %v", err)
	}
	if err := plugin.Stop(context.Background()); err != nil {
		t.Fatalf("stop SES plugin: %v", err)
	}

	err := plugin.Send(context.Background(), EmailMessage{To: []string{"editor@example.com"}})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected unavailable after stop, got %v", err)
	}
}
