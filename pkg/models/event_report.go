package models

import "time"

// EventReport is one "Report this page" message about a public event page.
// Contact is the reporter's own email address and is optional. There is no
// soft delete: a report the team removes is gone, contact included.
type EventReport struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
	EventID   uint      `gorm:"index;not null" json:"event_id"`
	Reason    string    `gorm:"type:text;not null" json:"reason"`
	Contact   string    `gorm:"type:varchar(200);not null;default:''" json:"contact"`
}
