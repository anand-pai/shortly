package loadtest

import (
	"context"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestParseCompanyMix(t *testing.T) {
	groups, err := ParseCompanyMix("whale:1:40,enterprise:2-11:20,small:12-100:40", 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []CompanyGroup{
		{Name: "whale", From: 1, To: 1, Share: 40},
		{Name: "enterprise", From: 2, To: 11, Share: 20},
		{Name: "small", From: 12, To: 100, Share: 40},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups %v", groups)
	}
	for i := range want {
		if groups[i] != want[i] {
			t.Fatalf("group %d = %+v, want %+v", i, groups[i], want[i])
		}
	}
	if groups[1].Size() != 10 || groups[1].IDs("zab") != "zab2-zab11" || groups[0].IDs("zab") != "zab1" {
		t.Fatalf("size %d ids %s %s", groups[1].Size(), groups[1].IDs("zab"), groups[0].IDs("zab"))
	}
	if g, err := ParseCompanyMix("  ", 1, 100); g != nil || err != nil {
		t.Fatalf("empty mix: %v %v", g, err)
	}
}

func TestParseCompanyMixErrors(t *testing.T) {
	cases := map[string]string{
		"shares not 100":  "a:1:40,b:2-100:50",
		"overlap":         "a:1-10:50,b:10-100:50",
		"outside pool":    "a:1:50,b:2-101:50",
		"below pool":      "a:0:50,b:2-100:50",
		"duplicate name":  "a:1:50,a:2-100:50",
		"bad name":        "A:1:50,b:2-100:50",
		"missing share":   "a:1,b:2-100:100",
		"reversed range":  "a:10-2:50,b:11-100:50",
		"zero share":      "a:1:0,b:2-100:100",
		"non numeric":     "a:x:50,b:2-100:50",
		"too many fields": "a:1:50:9,b:2-100:50",
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCompanyMix(spec, 1, 100); err == nil {
				t.Fatalf("expected an error for %q", spec)
			}
		})
	}
}

func TestCompanyPickerFollowsShares(t *testing.T) {
	groups, err := ParseCompanyMix("whale:1:40,enterprise:2-11:20,small:12-100:40", 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	p := newCompanyPicker("zab", 1, 100, groups)
	rng := rand.New(rand.NewSource(7))
	const draws = 200_000
	perGroup := make([]int, len(groups))
	perCompany := map[string]int{}
	for i := 0; i < draws; i++ {
		id, gi := p.pick(rng)
		if !strings.HasPrefix(id, "zab") || !companyIDPattern.MatchString(id) {
			t.Fatalf("company id %q", id)
		}
		n, err := strconv.Atoi(strings.TrimPrefix(id, "zab"))
		if err != nil || n < groups[gi].From || n > groups[gi].To {
			t.Fatalf("id %q is outside group %d (%+v)", id, gi, groups[gi])
		}
		perGroup[gi]++
		perCompany[id]++
	}
	for gi, g := range groups {
		got := float64(perGroup[gi]) / draws * 100
		if got < float64(g.Share)-1 || got > float64(g.Share)+1 {
			t.Fatalf("group %s got %.2f%%, want %d%%", g.Name, got, g.Share)
		}
	}
	if len(perCompany) != 100 {
		t.Fatalf("only %d of 100 companies were used", len(perCompany))
	}
	if perCompany["zab1"] < draws*38/100 {
		t.Fatalf("whale zab1 got %d of %d", perCompany["zab1"], draws)
	}
}

func TestCompanyPickerUniformWithoutMix(t *testing.T) {
	p := newCompanyPicker("zab", 1, 100, nil)
	rng := rand.New(rand.NewSource(3))
	seen := map[string]bool{}
	for i := 0; i < 20_000; i++ {
		id, gi := p.pick(rng)
		if gi != -1 {
			t.Fatalf("group %d without a mix", gi)
		}
		n, err := strconv.Atoi(strings.TrimPrefix(id, "zab"))
		if err != nil || n < 1 || n > 100 {
			t.Fatalf("company id %q", id)
		}
		seen[id] = true
	}
	if len(seen) != 100 {
		t.Fatalf("only %d of 100 companies were used", len(seen))
	}
}

func TestConfigValidateCompanies(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CompanyPrefix = "zab"
	cfg.CompanyStart = 1
	cfg.CompanyPool = 100
	cfg.CompanyMix = "whale:1:40,small:2-100:60"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.CompanyPrefix = "abc"
	if bad.Validate() == nil {
		t.Fatal("prefix without a leading z was accepted")
	}
	bad = cfg
	bad.CompanyStart = -1
	if bad.Validate() == nil {
		t.Fatal("negative company-start was accepted")
	}
	bad = cfg
	bad.CompanyMix = "whale:1:40,small:2-100:50"
	if bad.Validate() == nil {
		t.Fatal("mix that does not add up to 100 was accepted")
	}
}

// groupCreate records the company of each create.
type groupCreate struct {
	mu      sync.Mutex
	perID   map[string]int
	counter int
}

func (g *groupCreate) Create(_ context.Context, _ string, companyID string, _ int32) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.perID == nil {
		g.perID = map[string]int{}
	}
	g.perID[companyID]++
	g.counter++
	return strconv.FormatInt(int64(10_000_000+g.counter), 10), nil
}

func TestRunnerCompanyMix(t *testing.T) {
	cfg := fakeConfig("uniform")
	cfg.WritePercent = 100
	cfg.WarmupSlugs = 0
	cfg.CompanyPrefix = "zab"
	cfg.CompanyStart = 1
	cfg.CompanyPool = 10
	cfg.CompanyMix = "whale:1:60,small:2-10:40"
	create := &groupCreate{}
	sum := runCfg(t, cfg, create, &memClick{})

	if len(sum.CompanyGroups) != 2 {
		t.Fatalf("groups %+v", sum.CompanyGroups)
	}
	whale, small := sum.CompanyGroups[0], sum.CompanyGroups[1]
	if whale.Name != "whale" || whale.Companies != "zab1" || small.Companies != "zab2-zab10" || small.CompanyCount != 9 {
		t.Fatalf("group reports %+v %+v", whale, small)
	}
	if whale.Write.Count+small.Write.Count != sum.Write.Count {
		t.Fatalf("group writes %d+%d, total %d", whale.Write.Count, small.Write.Count, sum.Write.Count)
	}
	share := float64(whale.Write.Count) / float64(sum.Write.Count) * 100
	if share < 55 || share > 65 {
		t.Fatalf("whale share %.1f%%, want about 60%%", share)
	}
	create.mu.Lock()
	defer create.mu.Unlock()
	if create.perID["zab1"] == 0 || create.perID["zab10"] == 0 {
		t.Fatalf("per company creates %v", create.perID)
	}
	if create.perID["zab0"] != 0 || create.perID["zab11"] != 0 {
		t.Fatalf("company outside the pool was used: %v", create.perID)
	}
}
