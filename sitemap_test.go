package main

import (
	"testing"
	"time"
)

func TestSiteMapInitialize(t *testing.T) {
	t.Parallel()
	sm := &SiteMapRoot{}
	if err := sm.initialize(); err != nil {
		t.Error("initialize", err)
		return
	}
	if sm.NS != "http://www.sitemaps.org/schemas/sitemap/0.9" {
		t.Error("namespace", sm.NS)
	}
}

func TestSiteMapReorderLeftovers(t *testing.T) {
	t.Parallel()
	sm := &SiteMapRoot{}
	if err := sm.initialize(); err != nil {
		t.Fatal("initialize", err)
	}
	for _, name := range []string{"c.txt", "a.txt", "b.txt"} {
		if err := sm.AddFile("https://example.com", "index.html", name, time.Unix(1, 0)); err != nil {
			t.Fatal("add", name, err)
		}
	}
	sm.reorder([]string{"b.txt"})
	want := []string{"b.txt", "a.txt", "c.txt"}
	if len(sm.SiteList) != len(want) {
		t.Fatalf("SiteList length = %d, want %d", len(sm.SiteList), len(want))
	}
	for i, name := range want {
		if sm.SiteList[i].name != name {
			t.Errorf("SiteList[%d].name = %q, want %q", i, sm.SiteList[i].name, name)
		}
	}
}

func TestSiteMapAddFileAndLastMod(t *testing.T) {
	t.Parallel()
	sm := &SiteMapRoot{}
	if err := sm.AddFile("", "index.html", "a/index.html", time.Unix(1, 0)); err != nil {
		t.Error("add empty base", err)
	}
	if len(sm.SiteList) != 0 {
		t.Error("base empty should skip")
	}

	t1 := time.Unix(1, 0)
	t2 := time.Unix(5, 0)
	if err := sm.AddFile("https://example.com", "index.html", "a/index.html", t1); err != nil {
		t.Error("add file1", err)
	}
	if err := sm.AddFile("https://example.com", "index.html", "b/page.html", t2); err != nil {
		t.Error("add file2", err)
	}
	if len(sm.SiteList) != 2 {
		t.Error("size", len(sm.SiteList))
	}
	if sm.SiteList[0].URL != "https://example.com/a/" {
		t.Error("trimmed url", sm.SiteList[0].URL)
	}
	if !sm.LastMod().Equal(t2) {
		t.Error("lastmod", sm.LastMod(), t2)
	}
}
