package main

import (
	"bufio"
	"strings"
	"testing"
)

func TestSetupPromptEOFDoesNotAcceptDefaults(t *testing.T) {
	p := &setupPrompter{r: bufio.NewReader(strings.NewReader(""))}
	if p.ask("choice", "2") != "" || p.err == nil {
		t.Fatal("EOF was accepted as independent creation")
	}
	if p.yes("Install?", true) {
		t.Fatal("EOF accepted install")
	}
}
func TestSetupPromptOnlyAcceptsValidConfirmation(t *testing.T) {
	p := &setupPrompter{r: bufio.NewReader(strings.NewReader("yesterday\nno\n"))}
	if p.yes("Install?", false) {
		t.Fatal("invalid confirmation accepted")
	}
	p = &setupPrompter{r: bufio.NewReader(strings.NewReader("yes"))}
	if p.yes("Install?", false) {
		t.Fatal("unterminated input accepted")
	}
	p = &setupPrompter{r: bufio.NewReader(strings.NewReader("yes\n"))}
	if !p.yes("Install?", false) {
		t.Fatal("explicit confirmation rejected")
	}
}
