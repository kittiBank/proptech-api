// Package sms is the port for the SMS provider (phone OTP). Adapters: mock/ now, live/ later.
package sms

import "context"

// Sender sends one text message to a Thai phone number ("0812345678").
type Sender interface {
	Send(ctx context.Context, to, text string) error
}
