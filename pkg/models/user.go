package models

import (
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

type User struct {
	gorm.Model
	Email      string `gorm:"uniqueIndex;not null"`
	Name       string
	PictureURL string

	// Google OAuth - partial unique index created in migration (allows empty)
	GoogleID string `gorm:"index" json:"-"`

	// GitHub OAuth - partial unique index created in migration (allows empty)
	GitHubID string `gorm:"index" json:"-"`

	IsActive        bool       `gorm:"default:true"`
	TermsAcceptedAt *time.Time `gorm:"index"`

	// Speaker defaults — used to prefill the primary speaker on proposal submit.
	// All optional; editable via PUT /api/v0/me/profile.
	Bio      string
	JobTitle string
	Company  string
	// GORM would otherwise snake_case LinkedIn → "linked_in" (same way it
	// produces git_hub_id). Pin the column name so it matches the JSON field
	// and the existing SQL conventions on the speaker JSONB.
	LinkedIn string `gorm:"column:linkedin"`
	// IANA timezone name (e.g. "Europe/London"). Empty = not set.
	Timezone string
	// Photo: the speaker-default picture (a JPEG data URL), prefilled on every
	// new proposal. Kept out of normal user loads (it is ~100 KB and users are
	// read on every request): read and written with UserPhoto/SetUserPhoto.
	// The column is added at startup by server.EnsureUserPhotoColumn.
	Photo string `gorm:"-:all" json:"-"`
}

// UserPhoto returns the user's profile photo, "" when none.
func UserPhoto(db *gorm.DB, userID uint) (string, error) {
	var photo *string
	err := db.Raw("SELECT photo FROM users WHERE id = ?", userID).Scan(&photo).Error
	if err != nil || photo == nil {
		return "", err
	}
	return *photo, nil
}

// HasUserPhoto says whether the user has a profile photo, without loading it.
func HasUserPhoto(db *gorm.DB, userID uint) bool {
	var has bool
	db.Raw("SELECT photo IS NOT NULL AND photo <> '' FROM users WHERE id = ?", userID).Scan(&has)
	return has
}

// SetUserPhoto stores (or with "" removes) the user's profile photo.
func SetUserPhoto(db *gorm.DB, userID uint, photo string) error {
	var v interface{}
	if photo != "" {
		v = photo
	}
	return db.Exec("UPDATE users SET photo = ? WHERE id = ?", v, userID).Error
}

// CreatePartialUniqueIndexes creates partial unique indexes for fields that can be empty.
// This must be called after AutoMigrate.
//
// Partial unique indexes allow multiple rows with empty values while enforcing
// uniqueness for non-empty values. This is necessary because GORM's standard
// uniqueIndex doesn't support partial indexes natively.
func CreatePartialUniqueIndexes(db *gorm.DB) error {
	// Drop existing unique indexes if they exist (they may have been created by earlier versions).
	// We use IF EXISTS so these don't fail on fresh databases, but log warnings for other errors.
	if err := db.Exec("DROP INDEX IF EXISTS idx_users_google_id").Error; err != nil {
		slog.Warn("failed to drop google_id index", "error", err)
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_users_git_hub_id").Error; err != nil {
		slog.Warn("failed to drop git_hub_id index", "error", err)
	}
	if err := db.Exec("DROP INDEX IF EXISTS idx_users_api_key_hash").Error; err != nil {
		slog.Warn("failed to drop api_key_hash index", "error", err)
	}

	// Drop API key columns if they exist (cleanup from previous versions)
	if err := db.Exec("ALTER TABLE users DROP COLUMN IF EXISTS api_key_hash").Error; err != nil {
		slog.Warn("failed to drop api_key_hash column", "error", err)
	}
	if err := db.Exec("ALTER TABLE users DROP COLUMN IF EXISTS api_key_prefix").Error; err != nil {
		slog.Warn("failed to drop api_key_prefix column", "error", err)
	}

	// Create partial unique indexes that only apply to non-empty values
	if err := db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_id ON users (google_id) WHERE google_id != ''").Error; err != nil {
		return err
	}
	if err := db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_users_git_hub_id ON users (git_hub_id) WHERE git_hub_id != ''").Error; err != nil {
		return err
	}
	return nil
}

// GetUserByGoogleID looks up a user by their Google ID
func GetUserByGoogleID(db *gorm.DB, googleID string) (*User, error) {
	var user User
	if err := db.Where("google_id = ? AND is_active = ?", googleID, true).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetUserByGitHubID looks up a user by their GitHub ID
func GetUserByGitHubID(db *gorm.DB, gitHubID string) (*User, error) {
	var user User
	if err := db.Where("git_hub_id = ? AND is_active = ?", gitHubID, true).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// GetUserByEmail looks up a user by email.
// Returns gorm.ErrRecordNotFound if email is empty or user doesn't exist.
func GetUserByEmail(db *gorm.DB, email string) (*User, error) {
	if email == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var user User
	if err := db.Where("email = ?", email).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// CreateUser creates a new user
func CreateUser(db *gorm.DB, email, name, googleID, pictureURL string) (*User, error) {
	user := &User{
		Email:      email,
		Name:       name,
		GoogleID:   googleID,
		PictureURL: pictureURL,
		IsActive:   true,
	}

	if err := db.Create(user).Error; err != nil {
		return nil, err
	}

	return user, nil
}

// CreateOrUpdateUserFromGoogle creates or updates a user from Google OAuth data.
// Only matches by provider ID to prevent account takeover via email matching.
func CreateOrUpdateUserFromGoogle(db *gorm.DB, googleID, email, name, pictureURL string) (*User, error) {
	var user User

	// Only match by Google ID — never by email (prevents account takeover)
	err := db.Where("google_id = ?", googleID).First(&user).Error
	if err == nil {
		if !user.IsActive {
			return nil, fmt.Errorf("account is deactivated")
		}
		// Update only the fields that should change on login.
		// Using targeted Updates instead of Save to avoid overwriting
		// other fields like is_active (which would reactivate deactivated users).
		if err := db.Model(&user).Updates(map[string]interface{}{
			"email":       email,
			"name":        name,
			"picture_url": pictureURL,
		}).Error; err != nil {
			return nil, err
		}
		return &user, nil
	} else if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// Create new user
	user = User{
		Email:      email,
		Name:       name,
		GoogleID:   googleID,
		PictureURL: pictureURL,
		IsActive:   true,
	}
	if err := db.Create(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// AcceptTerms records the timestamp when a user accepted the Terms & Conditions.
func AcceptTerms(db *gorm.DB, userID uint) error {
	now := time.Now()
	return db.Model(&User{}).Where("id = ?", userID).
		Update("terms_accepted_at", now).Error
}

// CreateOrUpdateUserFromGitHub creates or updates a user from GitHub OAuth data.
// Only matches by provider ID to prevent account takeover via email matching.
func CreateOrUpdateUserFromGitHub(db *gorm.DB, gitHubID, email, name, pictureURL string) (*User, error) {
	var user User

	// Only match by GitHub ID — never by email (prevents account takeover)
	err := db.Where("git_hub_id = ?", gitHubID).First(&user).Error
	if err == nil {
		if !user.IsActive {
			return nil, fmt.Errorf("account is deactivated")
		}
		// Update only the fields that should change on login.
		// Using targeted Updates instead of Save to avoid overwriting
		// other fields like is_active (which would reactivate deactivated users).
		if err := db.Model(&user).Updates(map[string]interface{}{
			"email":       email,
			"name":        name,
			"picture_url": pictureURL,
		}).Error; err != nil {
			return nil, err
		}
		return &user, nil
	} else if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// Create new user
	user = User{
		Email:      email,
		Name:       name,
		GitHubID:   gitHubID,
		PictureURL: pictureURL,
		IsActive:   true,
	}
	if err := db.Create(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}
