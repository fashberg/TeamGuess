// Package directory: import rules for directory accounts (Entra ID or demo directory).
//
// Semantics: an account is imported if it is included (mode "all" or at least
// one include rule matches) and no exclude rule matches. A rule matches if ALL of its
// conditions match (AND); a condition matches if ONE of its values matches (OR).
// Example: location ∈ {München, Zürich} AND department ∈ {Vertrieb}.
package directory

import (
	"strings"
	"time"
)

type Field string

const (
	FieldGroup      Field = "group"      // Group membership (group name)
	FieldLocation   Field = "location"   // Location (officeLocation/city)
	FieldDepartment Field = "department" // Department
	FieldJobTitle   Field = "jobTitle"
	FieldEmail      Field = "email" // Email or UPN
	FieldName       Field = "name"  // Display name (e.g. "Anna Beispiel")
)

type Op string

const (
	OpEquals     Op = "equals"     // exact (case-insensitive)
	OpStartsWith Op = "startsWith" // Prefix, e.g. groups "TG-…"
	OpEndsWith   Op = "endsWith"   // Suffix, e.g. email "@acme.com" or name "(extern)"
	OpContains   Op = "contains"
)

type Condition struct {
	Field  Field    `json:"field"`
	Op     Op       `json:"op"`
	Values []string `json:"values"`
	Negate bool     `json:"negate,omitempty"` // "is not"
}

type Rule struct {
	Name       string      `json:"name,omitempty"`
	Conditions []Condition `json:"conditions"`
}

type Rules struct {
	Mode    string `json:"mode"` // all | rules
	Include []Rule `json:"include"`
	Exclude []Rule `json:"exclude"`
	// Default filters against resources (rooms, devices, shared mailboxes, Wi-Fi/service accounts).
	// Phrased as "Include…" so that stored rules without the field filter automatically.
	IncludeDisabled    bool `json:"includeDisabled,omitempty"`    // accounts disabled in Entra (e.g. room mailboxes)
	IncludeUnlicensed  bool `json:"includeUnlicensed,omitempty"`  // accounts without a license
	IncludeWithoutName bool `json:"includeWithoutName,omitempty"` // neither given name nor surname
	// Separator for multiple departments (tenant setting, not stored): department rules then
	// also match if only one of the parts matches. Set via WithSeparator.
	DepartmentSeparator string `json:"-"`
}

// WithSeparator returns the rules with the tenant's department separator ("" = off).
func (rs Rules) WithSeparator(sep string) Rules {
	rs.DepartmentSeparator = sep
	return rs
}

// Candidate is a directory account before import.
type Candidate struct {
	OID         string     `json:"oid"`
	Email       string     `json:"email"`
	UPN         string     `json:"upn"`
	DisplayName string     `json:"displayName"`
	GivenName   string     `json:"givenName"`
	Surname     string     `json:"surname"`
	Department  string     `json:"department"`
	JobTitle    string     `json:"jobTitle"`
	Location    string     `json:"location"`
	Groups      []string   `json:"groups"`
	ManagerOID  string     `json:"managerOid,omitempty"`
	Enabled     bool       `json:"enabled"`
	Licensed    bool       `json:"licensed"`
	HireDate    *time.Time `json:"hireDate,omitempty"`
}

func (c Condition) matchValue(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	for _, want := range c.Values {
		want = strings.ToLower(strings.TrimSpace(want))
		if want == "" {
			continue
		}
		switch c.Op {
		case OpStartsWith:
			if strings.HasPrefix(v, want) {
				return true
			}
		case OpEndsWith:
			if strings.HasSuffix(v, want) {
				return true
			}
		case OpContains:
			if strings.Contains(v, want) {
				return true
			}
		default:
			if v == want {
				return true
			}
		}
	}
	return false
}

// Match checks the condition; sep is the department separator ("" = off).
func (c Condition) Match(cand Candidate, sep string) bool {
	var hit bool
	switch c.Field {
	case FieldGroup:
		for _, g := range cand.Groups {
			if c.matchValue(g) {
				hit = true
				break
			}
		}
	case FieldLocation:
		hit = c.matchValue(cand.Location)
	case FieldDepartment:
		// raw value (backwards compatible) or one of the parts ("Vertrieb; Marketing" matches "Marketing")
		hit = c.matchValue(cand.Department)
		if !hit && sep != "" {
			for _, d := range SplitDepartments(cand.Department, sep) {
				if c.matchValue(d) {
					hit = true
					break
				}
			}
		}
	case FieldJobTitle:
		hit = c.matchValue(cand.JobTitle)
	case FieldEmail:
		hit = c.matchValue(cand.Email) || c.matchValue(cand.UPN)
	case FieldName:
		hit = c.matchValue(cand.DisplayName)
	}
	return hit != c.Negate
}

func (r Rule) Match(cand Candidate, sep string) bool {
	if len(r.Conditions) == 0 {
		return false
	}
	for _, c := range r.Conditions {
		if !c.Match(cand, sep) {
			return false
		}
	}
	return true
}

// Default: import all.
func Default() Rules { return Rules{Mode: "all"} }

// Evaluate returns whether the account is imported, and the reason ("" | "not_included" | name of the exclude rule).
func (rs Rules) Evaluate(cand Candidate) (bool, string) {
	switch {
	case !cand.Enabled && !rs.IncludeDisabled:
		return false, "disabled"
	case !cand.Licensed && !rs.IncludeUnlicensed:
		return false, "unlicensed"
	case strings.TrimSpace(cand.GivenName) == "" && strings.TrimSpace(cand.Surname) == "" && !rs.IncludeWithoutName:
		return false, "no_name"
	}
	included := rs.Mode != "rules"
	if !included {
		for _, r := range rs.Include {
			if r.Match(cand, rs.DepartmentSeparator) {
				included = true
				break
			}
		}
	}
	if !included {
		return false, "not_included"
	}
	for i, r := range rs.Exclude {
		if r.Match(cand, rs.DepartmentSeparator) {
			if r.Name != "" {
				return false, "excluded:" + r.Name
			}
			return false, "excluded:" + string(rune('1'+i))
		}
	}
	return true, ""
}

// GroupFilters returns the group conditions so that only relevant groups need to be loaded.
func (rs Rules) GroupFilters() (exact []string, prefixes []string) {
	seen := map[string]bool{}
	for _, list := range [][]Rule{rs.Include, rs.Exclude} {
		for _, r := range list {
			for _, c := range r.Conditions {
				if c.Field != FieldGroup {
					continue
				}
				for _, v := range c.Values {
					v = strings.TrimSpace(v)
					if v == "" || seen[string(c.Op)+v] {
						continue
					}
					seen[string(c.Op)+v] = true
					if c.Op == OpStartsWith {
						prefixes = append(prefixes, v)
					} else {
						exact = append(exact, v)
					}
				}
			}
		}
	}
	return exact, prefixes
}
