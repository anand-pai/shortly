package loadtest

import (
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	// companyPrefixPattern keeps every generated company_id valid for companyIDPattern.
	companyPrefixPattern = regexp.MustCompile(`^z[a-z0-9]*$`)
	groupNamePattern     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// CompanyGroup is a named set of consecutive company numbers that receives a
// fixed share of creates. Numbers are the suffix after the company prefix, so with
// prefix "zab" the group From=2 To=11 is zab2 .. zab11.
type CompanyGroup struct {
	Name  string
	From  int
	To    int
	Share int // percent of creates
}

// Size is the number of companies in the group.
func (g CompanyGroup) Size() int { return g.To - g.From + 1 }

// IDs is the group's company ids as text, for example "zab1" or "zab2-zab11".
func (g CompanyGroup) IDs(prefix string) string {
	if g.From == g.To {
		return prefix + strconv.Itoa(g.From)
	}
	return prefix + strconv.Itoa(g.From) + "-" + prefix + strconv.Itoa(g.To)
}

// ParseCompanyMix parses "name:range:share,name:range:share".
//
//	range  is N or N-M, company numbers inside [start, start+pool-1]
//	share  is the percent of creates, 1..100; shares must add up to 100
//
// Example: "whale:1:40,enterprise:2-11:20,small:12-100:40".
// An empty spec returns no groups, which means a uniform draw over the pool.
// Companies in the pool that no group lists receive no creates.
func ParseCompanyMix(spec string, start, pool int) ([]CompanyGroup, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	last := start + pool - 1
	var groups []CompanyGroup
	seen := make(map[string]bool)
	total := 0
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		fields := strings.Split(part, ":")
		if len(fields) != 3 {
			return nil, fmt.Errorf("company-mix entry %q must be name:range:share", part)
		}
		name := strings.TrimSpace(fields[0])
		if !groupNamePattern.MatchString(name) {
			return nil, fmt.Errorf("company-mix group name %q must match %s", name, groupNamePattern)
		}
		if seen[name] {
			return nil, fmt.Errorf("company-mix group %q is listed twice", name)
		}
		seen[name] = true

		from, to, err := parseCompanyRange(strings.TrimSpace(fields[1]))
		if err != nil {
			return nil, fmt.Errorf("company-mix group %q: %w", name, err)
		}
		if from < start || to > last {
			return nil, fmt.Errorf("company-mix group %q range %d-%d is outside the pool %d-%d", name, from, to, start, last)
		}
		share, err := strconv.Atoi(strings.TrimSpace(fields[2]))
		if err != nil || share < 1 || share > 100 {
			return nil, fmt.Errorf("company-mix group %q share %q must be a whole percent from 1 to 100", name, fields[2])
		}
		total += share
		groups = append(groups, CompanyGroup{Name: name, From: from, To: to, Share: share})
	}
	if total != 100 {
		return nil, fmt.Errorf("company-mix shares add up to %d, they must add up to 100", total)
	}
	byStart := append([]CompanyGroup(nil), groups...)
	sort.Slice(byStart, func(i, j int) bool { return byStart[i].From < byStart[j].From })
	for i := 1; i < len(byStart); i++ {
		if byStart[i].From <= byStart[i-1].To {
			return nil, fmt.Errorf("company-mix groups %q and %q overlap", byStart[i-1].Name, byStart[i].Name)
		}
	}
	return groups, nil
}

func parseCompanyRange(s string) (from, to int, err error) {
	lo, hi, isRange := strings.Cut(s, "-")
	from, err = strconv.Atoi(lo)
	if err != nil || from < 0 {
		return 0, 0, fmt.Errorf("range %q must be N or N-M", s)
	}
	if !isRange {
		return from, from, nil
	}
	to, err = strconv.Atoi(hi)
	if err != nil || to < from {
		return 0, 0, fmt.Errorf("range %q must be N or N-M with N <= M", s)
	}
	return from, to, nil
}

// companyIDRange returns prefix+start .. prefix+(start+n-1).
func companyIDRange(prefix string, start, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = prefix + strconv.Itoa(start+i)
	}
	return ids
}

// companyPicker chooses the company for each create.
// Without groups every company in the pool is equally likely. With groups, a
// group is chosen by its share and then a company inside it uniformly.
type companyPicker struct {
	ids    []string
	start  int
	groups []CompanyGroup
	slots  [100]uint8 // slot -> group index; each group owns Share slots
}

func newCompanyPicker(prefix string, start, pool int, groups []CompanyGroup) *companyPicker {
	p := &companyPicker{
		ids:    companyIDRange(prefix, start, pool),
		start:  start,
		groups: groups,
	}
	slot := 0
	for gi, g := range groups {
		for i := 0; i < g.Share && slot < len(p.slots); i++ {
			p.slots[slot] = uint8(gi)
			slot++
		}
	}
	return p
}

// pick returns the company id and its group index, or -1 when no mix is set.
func (p *companyPicker) pick(rng *rand.Rand) (string, int) {
	if len(p.groups) == 0 {
		return p.ids[rng.Intn(len(p.ids))], -1
	}
	gi := int(p.slots[rng.Intn(len(p.slots))])
	g := p.groups[gi]
	n := g.From + rng.Intn(g.Size())
	return p.ids[n-p.start], gi
}
