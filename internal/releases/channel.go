package releases

import (
	"broka/internal/catalog"
	"context"
	"errors"
	"time"
)

// Mirror is a combined catalog, signed offline with the same public key as
// the two independent Releases feeds. No token is sent to any of these URLs.
const Mirror = "https://raw.githubusercontent.com/Broka-org/Broka-Packages/signed/linux-amd64"
const minCommunityRelease = 17

type Feed struct {
	Source  string
	Index   catalog.Index
	Receipt []byte
}

type Channels struct {
	Programs, Packages Feed
}

func fetch(ctx context.Context, source string) Feed {
	receipt, err := catalog.Fetch(ctx, source, "catalog.json", 256<<10)
	if err != nil {
		return Feed{}
	}
	index, err := catalog.Decode(receipt, catalog.DefaultKey)
	if err != nil || index.Version < minCommunityRelease {
		return Feed{}
	}
	programs, packages := false, false
	for _, item := range index.Items {
		switch item.Kind {
		case "program":
			if source == catalog.Packages {
				return Feed{}
			}
			if item.ID == "broka" && item.File == "broka-linux-amd64" {
				programs = true
			}
		case "runtime", "plugin", "style":
			if source == catalog.Programs {
				return Feed{}
			}
			if item.Kind == "runtime" && item.ID == "forum-engine" {
				packages = true
			}
		default:
			return Feed{}
		}
	}
	if source != catalog.Packages && !programs || source != catalog.Programs && !packages {
		return Feed{}
	}
	return Feed{source, index, receipt}
}

// Official resolves complete releases only. Never combine a partial or older
// mirror with a newer signed channel, even while publication is in progress.
func Official(ctx context.Context) (Channels, error) {
	c, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	replies := make(chan Feed, 3)
	for _, src := range []string{catalog.Programs, catalog.Packages, Mirror} {
		go func() { replies <- fetch(c, src) }()
	}
	var channels Channels
	var mirror Feed
	for range 3 {
		f := <-replies
		switch f.Source {
		case catalog.Programs:
			channels.Programs = f
		case catalog.Packages:
			channels.Packages = f
		case Mirror:
			mirror = f
		}
	}
	pv, av, mv := channels.Programs.Index.Version, channels.Packages.Index.Version, mirror.Index.Version
	if mv > 0 && mv >= pv && mv >= av && (mv > pv || mv > av) {
		return Channels{mirror, mirror}, nil
	}
	if pv == 0 || av == 0 {
		return Channels{}, errors.New("no complete trusted community release")
	}
	return channels, nil
}
