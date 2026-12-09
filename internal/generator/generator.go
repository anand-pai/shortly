package generator

import (
	"context"
	"errors"
	"fmt"
)

const (
	// ChannelSMS is CreateUrlRequest.channel 0.
	ChannelSMS = 0
	// ChannelRCSWA is CreateUrlRequest.channel 1 (RCS and WhatsApp).
	ChannelRCSWA = 1
)

// Each channel has its own counter width. The id is
// [ region 2 | pod 10 | counter ], so the total width is counter + 12.
//
//	SMS    total 40 bits: [ region 2 | pod 10 | counter 28 ] -> '_' + 7 base62 chars (8 total)
//	RCS/WA total 58 bits: [ region 2 | pod 10 | counter 46 ] -> '_' + 10 base62 chars (11 total)
const (
	smsCounterBits   = 28
	rcsWaCounterBits = 46
)

var ErrInvalidChannel = errors.New("channel must be >= 0")

type idLayout struct {
	seqBits   uint
	totalBits int
	slugLen   int
	maxSeq    uint64
}

func layoutFor(counterBits uint) idLayout {
	totalBits := int(counterBits) + RegionBits + WorkerBits
	return idLayout{
		seqBits:   counterBits,
		totalBits: totalBits,
		slugLen:   encodedLen(totalBits),
		maxSeq:    uint64(1)<<counterBits - 1,
	}
}

func encodedLen(bits int) int {
	switch bits {
	case 40:
		return 8
	case 58:
		return 11
	default:
		return 0
	}
}

var channelLayouts = [ChannelRCSWA + 1]idLayout{
	ChannelSMS:   layoutFor(smsCounterBits),
	ChannelRCSWA: layoutFor(rcsWaCounterBits),
}

type SlugGenerator struct {
	prefixes [ChannelRCSWA + 1]uint64
	counters [ChannelRCSWA + 1]*InMemoryCounter
}

func NewSlugGenerator(ctx context.Context, store StateStore) (*SlugGenerator, error) {
	identity, err := GetWorkerIdentity()
	if err != nil {
		return nil, err
	}

	gen := &SlugGenerator{}
	for channel := 0; channel < len(gen.counters); channel++ {
		layout := channelLayouts[channel]
		startSeq, err := store.LoadInitialSequence(ctx, identity.RegionID, identity.WorkerID, uint64(channel))
		if err != nil {
			gen.Close()
			return nil, err
		}
		gen.prefixes[channel] = (identity.RegionID << (WorkerBits + layout.seqBits)) | (identity.WorkerID << layout.seqBits)
		gen.counters[channel] = NewInMemoryCounter(
			identity.RegionID,
			identity.WorkerID,
			uint64(channel),
			startSeq,
			layout.maxSeq,
			layout.seqBits,
			store,
		)
	}

	return gen, nil
}

// GenerateSlug increments one counter and encodes that counter's bit width.
// Channel 0 is SMS (40-bit id, '_' + 7 alphanumeric chars = 8-character slug).
// Channel 1 is RCS/WA (58-bit id, '_' + 10 alphanumeric chars = 11-character slug).
// Any other non-negative channel reuses the RCS/WA counter,
// so the slug stays unique, and the caller stores the original channel. The app
// maps that stored channel to url_type: 0 for channel 0 and 1, and 1 otherwise.
func (g *SlugGenerator) GenerateSlug(channel int) (string, error) {
	if channel < ChannelSMS {
		return "", fmt.Errorf("%w: %d", ErrInvalidChannel, channel)
	}
	layoutChannel := channel
	if channel > ChannelRCSWA {
		layoutChannel = ChannelRCSWA
	}

	seq, err := g.counters[layoutChannel].Next()
	if err != nil {
		return "", err
	}

	layout := channelLayouts[layoutChannel]
	raw := g.prefixes[layoutChannel] | seq
	return ToBase62(mixBits(raw, layout.totalBits), layout.totalBits)
}

func (g *SlugGenerator) Close() {
	for _, counter := range g.counters {
		if counter != nil {
			counter.Close()
		}
	}
}
