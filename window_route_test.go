package main

import "testing"

func TestValidateSubWindowRoute(t *testing.T) {
	valid := []string{
		"/",
		"/ide",
		"/ide/?machine=local&project=p1",
		"/settings?tab=plugins",
	}
	for _, r := range valid {
		got, err := validateSubWindowRoute(r)
		if err != nil || got != r {
			t.Fatalf("expected valid route %q, got %q err=%v", r, got, err)
		}
	}

	invalid := []string{
		"",
		"http://evil.example/foo",
		"//evil.example/foo",
		"/\\evil.example",
		"relative/path",
		"/bad\nline",
	}
	for _, r := range invalid {
		if _, err := validateSubWindowRoute(r); err == nil {
			t.Fatalf("expected invalid route %q to fail", r)
		}
	}
}

func TestIsIDERoute(t *testing.T) {
	if !isIDERoute("/ide") || !isIDERoute("/ide/") || !isIDERoute("/ide?a=1") {
		t.Fatal("expected /ide variants to match")
	}
	if isIDERoute("/identity") || isIDERoute("/") {
		t.Fatal("expected non-IDE routes not to match")
	}
}

func TestBuildIframeURL(t *testing.T) {
	u1 := buildIframeURL("http://127.0.0.1:8790", "", 51234, "tok123")
	if u1 != "http://127.0.0.1:8790/?vtlshell=1&vtlport=51234&vtltoken=tok123" {
		t.Fatalf("unexpected u1: %s", u1)
	}
	u2 := buildIframeURL("http://127.0.0.1:8790/", "/ide/?machine=local", 51234, "tok123")
	if u2 != "http://127.0.0.1:8790/ide/?machine=local&vtlshell=1&vtlport=51234&vtltoken=tok123" {
		t.Fatalf("unexpected u2: %s", u2)
	}
}

func TestParseStandaloneFlags(t *testing.T) {
	o := parseStandaloneFlags([]string{"--open-window", "--route", "/ide/?x=1", "--root", "/tmp/vtl"})
	if !o.standalone || o.wakeOnly || o.route != "/ide/?x=1" || o.explicitRoot != "/tmp/vtl" {
		t.Fatalf("unexpected opts: %+v", o)
	}
}
