package server

import (
 "strings"
 "testing"
)

func TestCatalogSnapshot(t *testing.T) {
 entries, err := parseRegistry(registrySnapshot)
 if err != nil { t.Fatal(err) }
 if len(entries) < 60 { t.Fatalf("incomplete registry: %d",len(entries)) }
 for _,e := range entries {
  if e.URL == "" || e.Name == "" || e.Category == "" || e.Impact == "" || e.Reason == "" { t.Fatalf("incomplete entry: %+v",e) }
  switch e.ID {
  case 37,49,51,52,56,70:
   if e.Impact != "high" { t.Errorf("list %d is not marked high risk",e.ID) }
  }
 }
}

func TestCatalogCount(t *testing.T) {
 data := "! Title: sample\n# comment\n[Adblock Plus]\n\n||example.org^\n0.0.0.0 example.net\n@@||example.com^\n"
 n,size,err := countCatalogRules(strings.NewReader(data),1024)
 if err != nil || n != 3 || size != int64(len(data)) { t.Fatalf("got %d %d %v",n,size,err) }
 if _,_,err := countCatalogRules(strings.NewReader(data),8); err == nil { t.Fatal("truncated file accepted") }
 if _,_,err := countCatalogRules(strings.NewReader("<html>error</html>"),1024); err == nil { t.Fatal("HTML accepted") }
 if broadFilterRule("@@||google.com^") || !broadFilterRule("||google.com^") || !broadFilterRule("/.*/") { t.Fatal("unexpected broad rule classification") }
}
