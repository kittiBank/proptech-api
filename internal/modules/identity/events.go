package identity

import "github.com/google/uuid"

// SendVerificationEmail is the job that mints a verify-email token and emails the link. It carries
// only the user id: the token is created by the worker, so it never sits in the outbox or RabbitMQ.
type SendVerificationEmail struct {
	UserID uuid.UUID `json:"userId"`
}

// MessageType is the job name.
func (SendVerificationEmail) MessageType() string { return "user.send_verification_email" }

// SendPasswordReset is the job that mints a reset token and emails the link.
type SendPasswordReset struct {
	UserID uuid.UUID `json:"userId"`
}

// MessageType is the job name.
func (SendPasswordReset) MessageType() string { return "user.send_password_reset" }

// UserDeleted is the event that a user closed their account. Modules stop showing what the user
// published; personal data goes later, through DataOwner.
type UserDeleted struct {
	UserID uuid.UUID `json:"userId"`
}

// MessageType is the event type.
func (UserDeleted) MessageType() string { return "user.deleted" }

// BuildDataExport is the job that builds a data export and emails its link.
type BuildDataExport struct {
	ExportID uuid.UUID `json:"exportId"`
}

// MessageType is the job name.
func (BuildDataExport) MessageType() string { return "user.data_export" }

// ExpireDataExport is the delayed job that deletes an export once its link has expired.
type ExpireDataExport struct {
	ExportID uuid.UUID `json:"exportId"`
}

// MessageType is the job name.
func (ExpireDataExport) MessageType() string { return "user.data_export_expire" }

// SweepClosedAccounts is the daily job that finds closed accounts past their grace period.
type SweepClosedAccounts struct{}

// MessageType is the job name.
func (SweepClosedAccounts) MessageType() string { return "user.closed_sweep" }

// AnonymiseUser is the job that removes the personal data of one closed account.
type AnonymiseUser struct {
	UserID uuid.UUID `json:"userId"`
}

// MessageType is the job name.
func (AnonymiseUser) MessageType() string { return "user.anonymise" }
