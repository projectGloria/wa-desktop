package main

import (
	"context"
	"testing"
)

func TestNavigationURLPreservesFragment(t *testing.T) {
	const raw = "https://example.org/page?x=1#/account%20settings"
	if got, err := navigationURL(raw); err != nil || got != raw {
		t.Fatalf("destination %q: %v", got, err)
	}
	if _, err := navigationURL("file:///example"); err == nil {
		t.Fatal("unexpected URL scheme")
	}
}

func TestCloseWithoutTray(t *testing.T) {
	a := NewApp(nil, nil, true)
	if a.beforeClose(context.Background()) {
		t.Fatal("close hidden with no tray")
	}
}
