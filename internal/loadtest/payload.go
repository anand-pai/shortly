package loadtest

import (
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"path"
	"regexp"
	"strconv"
)

const urlAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// longURLExamples are real https destinations. The generator appends a lowercase
// alphanumeric token so each stored long URL stays a valid URL of the requested size.
var longURLExamples = []string{
	"https://www.google.com/search?q=",
	"https://en.wikipedia.org/wiki/",
	"https://www.youtube.com/watch?v=",
	"https://github.com/search?q=",
	"https://www.amazon.com/s?k=",
	"https://news.ycombinator.com/item?id=",
	"https://www.reddit.com/search/?q=",
	"https://maps.google.com/maps?q=",
	"https://medium.com/search?q=",
	"https://stackoverflow.com/search?q=",
}

var (
	errBadSlug       = errors.New("short url did not contain a slug")
	slugPattern      = regexp.MustCompile(`^(?:[0-9A-Za-z_-]{8}|[0-9A-Za-z]{9}|[0-9A-Za-z]{11})$`)
	companyIDPattern = regexp.MustCompile(`^z[a-z0-9]+$`)
)

func minLongURLBytes() int {
	longest := 0
	for _, base := range longURLExamples {
		if len(base) > longest {
			longest = len(base)
		}
	}
	return longest + 1
}

func companyIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "z" + strconv.Itoa(i)
	}
	return ids
}

type urlGen struct {
	n   int
	buf []byte
}

func newURLGen(n int) *urlGen {
	if n < minLongURLBytes() {
		n = minLongURLBytes()
	}
	return &urlGen{n: n}
}

func (g *urlGen) next(rng *rand.Rand) string {
	base := longURLExamples[rng.Intn(len(longURLExamples))]
	n := g.n
	if n < len(base)+1 {
		n = len(base) + 1
	}
	if cap(g.buf) < n {
		g.buf = make([]byte, n)
	}
	g.buf = g.buf[:n]
	copy(g.buf, base)
	for i := len(base); i < n; i++ {
		g.buf[i] = urlAlphabet[rng.Intn(len(urlAlphabet))]
	}
	return string(g.buf)
}

func realisticLongURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return false
	}
	for _, base := range longURLExamples {
		if len(raw) > len(base) && raw[:len(base)] == base {
			return true
		}
	}
	return false
}

func slugFromShortURL(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s", errBadSlug, err.Error())
	}
	slug := path.Base(parsed.Path)
	if !slugPattern.MatchString(slug) {
		return "", fmt.Errorf("%w: %q", errBadSlug, raw)
	}
	return slug, nil
}
