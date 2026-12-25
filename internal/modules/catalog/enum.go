// Package catalog is the public catalog: listings, developer projects, agents' pages, stations,
// places and categories (BE-13). Search (BE-14) and posting (BE-17) build on it.
package catalog

// PropertyType is what is for sale or rent.
type PropertyType string

// Property types. Projects only use the first three.
const (
	TypeCondo      PropertyType = "condo"
	TypeHouse      PropertyType = "house"
	TypeTownhouse  PropertyType = "townhouse"
	TypeLand       PropertyType = "land"
	TypeCommercial PropertyType = "commercial"
)

// Valid reports whether t is a known type.
func (t PropertyType) Valid() bool { return t.ForProject() || t == TypeLand || t == TypeCommercial }

// ForProject reports whether developers build projects of this type.
func (t PropertyType) ForProject() bool {
	return t == TypeCondo || t == TypeHouse || t == TypeTownhouse
}

// ListingMode is the FE's buy or rent.
type ListingMode string

// Listing modes.
const (
	ModeBuy  ListingMode = "buy"
	ModeRent ListingMode = "rent"
)

// Deal is what the lister offers.
type Deal string

// Deals.
const (
	DealSale Deal = "sale"
	DealRent Deal = "rent"
	DealBoth Deal = "both"
)

// Valid reports whether d is a known deal.
func (d Deal) Valid() bool { return d == DealSale || d == DealRent || d == DealBoth }

// ListingStatus is the lifecycle state of a listing. Drafts live in posting.
type ListingStatus string

// Listing statuses.
const (
	ListingPendingReview ListingStatus = "pending_review"
	ListingPublished     ListingStatus = "published"
	ListingRejected      ListingStatus = "rejected"
	ListingExpired       ListingStatus = "expired"
	ListingClosed        ListingStatus = "closed"
)

// Valid reports whether s is a known status.
func (s ListingStatus) Valid() bool {
	switch s {
	case ListingPendingReview, ListingPublished, ListingRejected, ListingExpired, ListingClosed:
		return true
	}
	return false
}

// ClosedReason is why a listing stopped being live.
type ClosedReason string

// Closed reasons.
const (
	ClosedSold    ClosedReason = "sold"
	ClosedRented  ClosedReason = "rented"
	ClosedRemoved ClosedReason = "removed"
)

// Valid reports whether r is a known reason.
func (r ClosedReason) Valid() bool {
	return r == ClosedSold || r == ClosedRented || r == ClosedRemoved
}

// PosterKind is who posted the listing.
type PosterKind string

// Poster kinds.
const (
	PosterOwner     PosterKind = "owner"
	PosterAgent     PosterKind = "agent"
	PosterDeveloper PosterKind = "developer"
)

// Valid reports whether k is a known kind.
func (k PosterKind) Valid() bool {
	return k == PosterOwner || k == PosterAgent || k == PosterDeveloper
}

// ProjectStatus is how far a project is.
type ProjectStatus string

// Project statuses.
const (
	ProjectPreSale           ProjectStatus = "pre-sale"
	ProjectUnderConstruction ProjectStatus = "under-construction"
	ProjectReady             ProjectStatus = "ready"
)

// Valid reports whether s is a known status.
func (s ProjectStatus) Valid() bool {
	return s == ProjectPreSale || s == ProjectUnderConstruction || s == ProjectReady
}

// ProjectSort is the order of GET /projects.
type ProjectSort string

// Project sorts.
const (
	SortNewest     ProjectSort = "-launchedAt"
	SortPriceAsc   ProjectSort = "startingPrice"
	SortPriceDesc  ProjectSort = "-startingPrice"
	SortCompletion ProjectSort = "completionYear"
)

// Valid reports whether s is a known sort.
func (s ProjectSort) Valid() bool {
	return s == SortNewest || s == SortPriceAsc || s == SortPriceDesc || s == SortCompletion
}

// ValidLine reports whether id is a transit line of the contract (TransitLineId).
func ValidLine(id string) bool {
	return id == "bts-sukhumvit" || id == "bts-silom" || id == "mrt-blue"
}
