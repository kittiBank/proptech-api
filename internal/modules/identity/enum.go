package identity

// AccountType is what the user does on the site (users.account_type, FE UserRole + developer).
type AccountType string

// Account types; "" = not chosen yet (before onboarding).
const (
	AccountSeeker    AccountType = "seeker"
	AccountOwner     AccountType = "owner"
	AccountAgent     AccountType = "agent"
	AccountDeveloper AccountType = "developer"
)

// Valid reports whether a is a known account type.
func (a AccountType) Valid() bool {
	switch a {
	case AccountSeeker, AccountOwner, AccountAgent, AccountDeveloper:
		return true
	}
	return false
}

// UserStatus is whether the account may sign in.
type UserStatus string

// Statuses; pending KYC is derived from KYC, not stored.
const (
	StatusActive    UserStatus = "active"
	StatusSuspended UserStatus = "suspended"
	StatusBanned    UserStatus = "banned"
)

// Valid reports whether s is a known status.
func (s UserStatus) Valid() bool {
	return s == StatusActive || s == StatusSuspended || s == StatusBanned
}

// JoinedVia is how the account was created.
type JoinedVia string

// Sign-up channels.
const (
	JoinedEmail  JoinedVia = "email"
	JoinedGoogle JoinedVia = "google"
	JoinedLINE   JoinedVia = "line"
)

// Valid reports whether j is a known channel.
func (j JoinedVia) Valid() bool { return j == JoinedEmail || j == JoinedGoogle || j == JoinedLINE }

// TokenPurpose is what an emailed token does.
type TokenPurpose string

// Token purposes.
const (
	PurposeVerifyEmail   TokenPurpose = "verify_email"
	PurposeResetPassword TokenPurpose = "reset_password"
)

// Valid reports whether p is a known purpose.
func (p TokenPurpose) Valid() bool { return p == PurposeVerifyEmail || p == PurposeResetPassword }

// ConsentKind is a legal document a user accepts or declines.
type ConsentKind string

// Consent kinds.
const (
	ConsentTerms     ConsentKind = "terms"
	ConsentPrivacy   ConsentKind = "privacy"
	ConsentMarketing ConsentKind = "marketing"
)

// Valid reports whether k is a known consent kind.
func (k ConsentKind) Valid() bool {
	return k == ConsentTerms || k == ConsentPrivacy || k == ConsentMarketing
}

// ExportStatus is where a data export is.
type ExportStatus string

// Export statuses.
const (
	ExportPending ExportStatus = "pending"
	ExportReady   ExportStatus = "ready"
	ExportFailed  ExportStatus = "failed"
	ExportExpired ExportStatus = "expired"
)

// Valid reports whether s is a known export status.
func (s ExportStatus) Valid() bool {
	return s == ExportPending || s == ExportReady || s == ExportFailed || s == ExportExpired
}
