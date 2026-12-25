package admin

import (
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

// EmailAvailability reports whether transactional email can be delivered.
// Messages themselves are queued through services and sent by the outbox.
type EmailAvailability interface {
	IsConfigured() bool
}

var emailServiceFactory = func() EmailAvailability {
	return &services.EmailService{}
}

var storageClientFactory = func(site *models.Site) storage.Client {
	return storage.NewClientForSite(site)
}

func SetEmailServiceFactoryForTests(factory func() EmailAvailability) func() {
	previous := emailServiceFactory
	emailServiceFactory = factory
	return func() {
		emailServiceFactory = previous
	}
}

func SetStorageClientFactoryForTests(factory func(site *models.Site) storage.Client) func() {
	previous := storageClientFactory
	storageClientFactory = factory
	return func() {
		storageClientFactory = previous
	}
}
