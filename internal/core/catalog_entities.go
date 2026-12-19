package core

import (
	"bytes"
	"encoding/json"
	"slices"
	"unique"
)

// Identical immutable card data is shared across channels and filters within
// one account and endpoint. A changed card creates a new version, leaving
// older pages untouched. Handles disappear with the last referencing page.
type cardVersion struct {
	namespace string
	body      string
}
type pageCard struct {
	version         unique.Handle[cardVersion]
	badge, subtitle string
	progress        int
}
type sharedFeed struct {
	header  []byte
	items   []pageCard
	shelves [][]pageCard
}

func shareCards(namespace string, rows []MediaCard) []pageCard {
	if rows == nil {
		return nil
	}
	refs := make([]pageCard, len(rows))
	for i, card := range rows {
		ref := &refs[i]
		ref.badge, ref.subtitle, ref.progress = card.Badge, card.Subtitle, card.ProgressSec
		card.Badge, card.Subtitle, card.ProgressSec = "", "", 0
		// The complete page has already passed JSON encoding.
		b, _ := json.Marshal(card)
		ref.version = unique.Make(cardVersion{namespace, string(b)})
	}
	return refs
}

func shareFeed(namespace string, p FeedPage) *sharedFeed {
	f := &sharedFeed{items: shareCards(namespace, p.Items), shelves: make([][]pageCard, len(p.Shelves))}
	p.Items = nil
	p.Shelves = slices.Clone(p.Shelves)
	for i := range p.Shelves {
		f.shelves[i] = shareCards(namespace, p.Shelves[i].Items)
		p.Shelves[i].Items = nil
	}
	f.header, _ = json.Marshal(p)
	return f
}

func restoreCards(refs []pageCard, rows *[]MediaCard) error {
	if refs == nil {
		return nil
	}
	var b bytes.Buffer
	b.WriteByte('[')
	for i, r := range refs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(r.version.Value().body)
	}
	b.WriteByte(']')
	if err := decodeCatalog(b.Bytes(), rows); err != nil {
		return err
	}
	for i, r := range refs {
		card := &(*rows)[i]
		card.Badge, card.Subtitle, card.ProgressSec = r.badge, r.subtitle, r.progress
	}
	return nil
}

func (e catalogEntry) decode(dst any) error {
	if e.page == nil {
		return decodeCatalog(e.data, dst)
	}
	p := dst.(*FeedPage)
	if err := decodeCatalog(e.page.header, p); err != nil {
		return err
	}
	if err := restoreCards(e.page.items, &p.Items); err != nil {
		return err
	}
	for i, refs := range e.page.shelves {
		if err := restoreCards(refs, &p.Shelves[i].Items); err != nil {
			return err
		}
	}
	return nil
}
