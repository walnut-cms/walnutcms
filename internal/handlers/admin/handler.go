package admin

import "gorm.io/gorm"

// Handler serves the admin API. Every database access goes through db,
// which the router injects, so handlers never reach for process-global state.
type Handler struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Handler {
	return &Handler{db: db}
}
