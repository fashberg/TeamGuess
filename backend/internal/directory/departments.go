package directory

import "strings"

// DepartmentSeparators: allowed separators for multiple departments ("" = off).
var DepartmentSeparators = []string{"", ";", "/", "-", "|"}

// ValidDepartmentSeparator: "" (off) or one of the allowed separators.
func ValidDepartmentSeparator(sep string) bool {
	for _, s := range DepartmentSeparators {
		if s == sep {
			return true
		}
	}
	return false
}

// SplitDepartments splits a department value at the (single) configured separator: whitespace is
// trimmed, empty parts are dropped, duplicates (case-insensitive) are discarded, the
// order is kept – the first part is the primary department. Without separator: the whole value.
func SplitDepartments(raw, sep string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if sep == "" || !ValidDepartmentSeparator(sep) {
		return []string{raw}
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, sep) {
		p = strings.TrimSpace(p)
		if p == "" || seen[strings.ToLower(p)] {
			continue
		}
		seen[strings.ToLower(p)] = true
		out = append(out, p)
	}
	return out
}

// JoinDepartments joins multiple departments back into one value (e.g. for the profile form),
// so that SplitDepartments with the same separator yields the same list again.
func JoinDepartments(names []string, sep string) string {
	switch sep {
	case "": // off: should yield only one department
		return strings.Join(names, " ")
	case ";":
		return strings.Join(names, "; ")
	default:
		return strings.Join(names, " "+sep+" ")
	}
}
