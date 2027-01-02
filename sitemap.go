package main

import (
	"cmp"
	"encoding/xml"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
)

type SiteMapRoot struct {
	XMLName  xml.Name   `xml:"urlset"`
	NS       string     `xml:"xmlns,attr"`
	SiteList []*SiteURL `xml:"url"`
}

func (root SiteMapRoot) LastMod() time.Time {
	res := time.Unix(0, 0)
	for _, v := range root.SiteList {
		if res.Before(v.UpdatedAt) {
			res = v.UpdatedAt
		}
	}
	return res
}

type SiteURL struct {
	URL       string    `xml:"loc"`
	UpdatedAt time.Time `xml:"lastmod"`
	name      string
}

func (r *SiteMapRoot) initialize() error {
	r.NS = "http://www.sitemaps.org/schemas/sitemap/0.9"
	return nil
}

func (r *SiteMapRoot) AddFile(baseurl string, indexname string, filename string, updated time.Time) error {
	if baseurl == "" {
		return nil
	}
	u, err := url.JoinPath(baseurl, filename)
	if err != nil {
		slog.Error("joinpath", "base", baseurl, "name", filename)
		return err
	}
	if strings.HasSuffix(u, "/"+indexname) {
		u = strings.TrimSuffix(u, indexname)
	}
	r.SiteList = append(r.SiteList, &SiteURL{URL: u, UpdatedAt: updated, name: filename})
	return nil
}

// reorder rewrites SiteList to follow names, the archive entry order. Entries
// not present in names (for example skipped ones) follow in name order.
func (r *SiteMapRoot) reorder(names []string) {
	if len(r.SiteList) == 0 {
		return
	}
	byName := make(map[string]*SiteURL, len(r.SiteList))
	for _, v := range r.SiteList {
		byName[v.name] = v
	}
	ordered := make([]*SiteURL, 0, len(r.SiteList))
	for _, name := range names {
		if v, ok := byName[name]; ok {
			ordered = append(ordered, v)
			delete(byName, name)
		}
	}
	rest := make([]*SiteURL, 0, len(byName))
	for _, v := range byName {
		rest = append(rest, v)
	}
	slices.SortFunc(rest, func(a, b *SiteURL) int { return cmp.Compare(a.name, b.name) })
	r.SiteList = append(ordered, rest...)
}
