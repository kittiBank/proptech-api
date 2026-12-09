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
