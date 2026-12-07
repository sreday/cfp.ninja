package models

import "time"

// EventSlugAlias keeps an event's former slug working after a rename:
// /e/<old slug> resolves to the event that now lives under a new slug.
type EventSlugAlias struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Slug      string    `gorm:"uniqueIndex;not null" json:"slug"`
	EventID   uint      `gorm:"index;not null" json:"event_id"`
	CreatedAt time.Time `json:"created_at"`
}
