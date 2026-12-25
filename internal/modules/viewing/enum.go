package viewing

// LeadChannel is how someone contacted the lister.
type LeadChannel string

// Lead channels.
const (
	LeadCall LeadChannel = "call"
	LeadChat LeadChannel = "chat"
	LeadLine LeadChannel = "line"
	LeadForm LeadChannel = "form"
)

// Valid reports whether c is a known channel.
func (c LeadChannel) Valid() bool {
	return c == LeadCall || c == LeadChat || c == LeadLine || c == LeadForm
}
