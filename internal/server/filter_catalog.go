package server

import (
 "bufio"
 "encoding/json"
 _ "embed"
 "fmt"
 "io"
 "net/http"
 "net/url"
 "slices"
 "strings"
 "sync"
 "time"

 "github.com/gigabytegrove/adguard-cluster-manager/internal/security"
)

const registryRoot = "https://adguardteam.github.io/HostlistsRegistry/assets/"
const catalogLimit = 64 << 20

//go:embed filter_registry.json
var registrySnapshot []byte

type registryIndex struct {
 Filters []struct {
  ID int `json:"filterId"`
  Group int `json:"groupId"`
  Name string `json:"name"`
  Deprecated bool `json:"deprecated"`
  Description string `json:"description"`
  Tags []int `json:"tags"`
  Homepage string `json:"homepage"`
  Version string `json:"version"`
  Updated string `json:"timeUpdated"`
 } `json:"filters"`
 Groups []struct {
  ID int `json:"groupId"`
  Name string `json:"groupName"`
 } `json:"groups"`
}

type catalogEntry struct {
 ID int `json:"id"`
 Name string `json:"name"`
 URL string `json:"url"`
 Homepage string `json:"homepage"`
 Category string `json:"category"`
 Group string `json:"group"`
 Description string `json:"description"`
 Impact string `json:"impact"`
 Reason string `json:"reason"`
 Version string `json:"version"`
 Updated string `json:"updated"`
 Deprecated bool `json:"deprecated"`
 Rules *int `json:"rules"`
 Bytes int64 `json:"bytes"`
 Measured string `json:"measured,omitempty"`
 CountError string `json:"countError,omitempty"`
}

var registryClient = &http.Client{
 Timeout: 60*time.Second,
 CheckRedirect: func(r *http.Request, via []*http.Request) error {
  if len(via) >= 3 || r.URL.Scheme != "https" || r.URL.Host != "adguardteam.github.io" || !strings.HasPrefix(r.URL.Path, "/HostlistsRegistry/assets/") || r.URL.User != nil {
   return fmt.Errorf("registry redirect refused")
  }
  return nil
 },
}

func catalogRisk(e *catalogEntry, tags []int) {
 e.Category = e.Group
 e.Impact = "unknown"
 e.Reason = "Not independently classified; review the list's purpose and test critical services."
 for _, p := range security.Presets {
  if p.URL == e.URL {
   e.Category, e.Impact, e.Reason = p.Category, p.Impact, p.About
   break
  }
 }
 switch e.ID {
 case 24, 27, 33, 3, 4, 53, 59, 69:
  e.Category, e.Impact, e.Reason = "ads", "medium", "General advertising or tracking restrictions; legitimate sites or features can be affected."
 case 12, 31, 42, 50, 8, 9, 41, 62:
  e.Category, e.Impact, e.Reason = "malware", "low", "Targets known threats or unwanted software; false positives remain possible."
 case 37:
  e.Category, e.Impact, e.Reason = "service", "high", "Blocks Google services, including YouTube; sign-in, APIs and embedded services may fail."
 case 52, 54, 55, 56, 68:
  e.Impact = "high"
  if e.ID == 68 { e.Category, e.Reason = "abuse", "Blocks URL shorteners, including legitimate links in messages and websites." }
 case 45:
  e.Category, e.Impact, e.Reason = "allow", "high", "Contains exceptions that permit affiliate and tracking links; can weaken existing filtering."
 case 6, 60, 61, 63, 65, 66, 67, 72, 73, 7:
  e.Category, e.Impact, e.Reason = "iot", "medium", "Targets device or platform traffic; applications, streaming, sign-in or device features may be affected."
 case 46, 47, 57:
  e.Category, e.Impact, e.Reason = "content", "medium", "Intentionally removes access to a category of sites; verify that users do not need them."
 case 71:
  e.Category, e.Impact, e.Reason = "malware", "medium", "Rebinding protection may affect services that intentionally resolve to private network addresses."
 }
 if e.Impact == "unknown" && e.Group == "Regional" {
  e.Impact, e.Reason = "medium", "Regional filtering; review the supported region and potential local site breakage."
 }
 if slices.Contains(tags, 111) {
  e.Impact = "high"
  e.Reason = "Marked problematic by the AdGuard registry. " + e.Reason
 }
}

func parseRegistry(b []byte) ([]catalogEntry, error) {
 var idx registryIndex
 if err := json.Unmarshal(b, &idx); err != nil { return nil, err }
 if len(idx.Filters) == 0 || len(idx.Filters) > 1000 { return nil, fmt.Errorf("unexpected registry size") }
 groups := map[int]string{}
 for _, g := range idx.Groups { groups[g.ID] = g.Name }
 seen := map[int]bool{}
 out := make([]catalogEntry, 0, len(idx.Filters))
 for _, f := range idx.Filters {
  if f.ID <= 0 || f.Name == "" || seen[f.ID] { return nil, fmt.Errorf("invalid registry entry") }
  seen[f.ID] = true
  e := catalogEntry{ID:f.ID, Name:f.Name, URL:fmt.Sprintf("%sfilter_%d.txt", registryRoot, f.ID), Group:groups[f.Group], Description:f.Description, Version:f.Version, Updated:f.Updated, Deprecated:f.Deprecated}
  if e.Group == "" { e.Group = "Other" }
  if u, err := url.Parse(f.Homepage); err == nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") { e.Homepage = f.Homepage }
  catalogRisk(&e, f.Tags)
  out = append(out, e)
 }
 return out,nil
}

func registryGet(path string) (io.ReadCloser, error) {
 res, err := registryClient.Get(registryRoot + path)
 if err != nil { return nil, err }
 if res.StatusCode != http.StatusOK {
  res.Body.Close()
  return nil, fmt.Errorf("registry returned %s",res.Status)
 }
 return res.Body,nil
}

// countCatalogRules counts records, not distinct domains or effective matches.
func countCatalogRules(r io.Reader, limit int64) (int, int64, error) {
 lr := &io.LimitedReader{R:r,N:limit+1}
 sc := bufio.NewScanner(lr)
 sc.Buffer(make([]byte, 64<<10), 1<<20)
 n := 0
 for sc.Scan() {
  l := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
  if l == "" || strings.HasPrefix(l,"!") || strings.HasPrefix(l,"#") || strings.HasPrefix(l,"[") { continue }
  low := strings.ToLower(l)
  if strings.HasPrefix(low,"<html") || strings.HasPrefix(low,"<!doctype") { return 0,0,fmt.Errorf("received HTML") }
  n++
 }
 if err := sc.Err(); err != nil { return 0,0,err }
 if lr.N == 0 { return 0,0,fmt.Errorf("list exceeds measurement limit") }
 if n == 0 { return 0,0,fmt.Errorf("no filter records") }
 return n,limit+1-lr.N,nil
}

var filterCatalog struct {
 sync.Mutex
 Entries []catalogEntry
 Loading bool
 Last time.Time
 Source string
 Error string
}

func catalogView() any {
 filterCatalog.Lock()
 defer filterCatalog.Unlock()
 if filterCatalog.Entries == nil {
  filterCatalog.Entries, _ = parseRegistry(registrySnapshot)
  filterCatalog.Source = "Bundled registry snapshot"
 }
 if !filterCatalog.Loading && time.Since(filterCatalog.Last) >= 12*time.Hour {
  filterCatalog.Loading = true
  go refreshCatalog()
 }
 return map[string]any{"entries":slices.Clone(filterCatalog.Entries),"loading":filterCatalog.Loading,"source":filterCatalog.Source,"error":filterCatalog.Error}
}

func refreshCatalog() {
 defer func(){
  filterCatalog.Lock()
  filterCatalog.Loading = false
  filterCatalog.Last = time.Now()
  filterCatalog.Unlock()
 }()
 b,err := registryGet("filters.json")
 if err == nil {
  var raw []byte
  raw,err = io.ReadAll(io.LimitReader(b, (2<<20)+1))
  b.Close()
  if err == nil && len(raw)>2<<20 { err = fmt.Errorf("registry index too large") }
  if err == nil {
   var entries []catalogEntry
   entries,err = parseRegistry(raw)
   if err == nil {
    filterCatalog.Lock()
    old := map[int]catalogEntry{}
    for _, v := range filterCatalog.Entries { old[v.ID] = v }
    for i := range entries {
     prev := old[entries[i].ID]
     if prev.Version == entries[i].Version && prev.Updated == entries[i].Updated {
      entries[i].Rules,entries[i].Bytes,entries[i].Measured = prev.Rules,prev.Bytes,prev.Measured
     }
    }
    filterCatalog.Entries = entries
    filterCatalog.Source = "Live AdGuard registry"
    filterCatalog.Error = ""
    filterCatalog.Unlock()
   }
  }
 }
 if err != nil {
  filterCatalog.Lock()
  filterCatalog.Error = "Live catalog refresh failed; showing last available metadata."
  filterCatalog.Unlock()
 }
 filterCatalog.Lock()
 entries := slices.Clone(filterCatalog.Entries)
 filterCatalog.Unlock()
 // Sequential downloads prevent dozens of simultaneous requests and memory spikes.
 for i,e := range entries {
  if e.Deprecated || e.Rules != nil { continue }
  r,err := registryGet(fmt.Sprintf("filter_%d.txt",e.ID))
  var n int
  var size int64
  if err == nil {
   n,size,err = countCatalogRules(r,catalogLimit)
   r.Close()
  }
  filterCatalog.Lock()
  if err == nil {
   filterCatalog.Entries[i].Rules = &n
   filterCatalog.Entries[i].Bytes = size
   filterCatalog.Entries[i].Measured = time.Now().UTC().Format(time.RFC3339)
   filterCatalog.Entries[i].CountError = ""
  } else {
   filterCatalog.Entries[i].CountError = "Count unavailable"
  }
  filterCatalog.Unlock()
 }
}

// These are examples of clearly broad rules, not a complete filter parser.
func broadFilterRule(l string) bool {
 l = strings.ToLower(strings.TrimSpace(l))
 switch l {
 case "*", "*^", "||*^", "/.*/", "/^.*$/", "||com^", "||net^", "||org^", "||google.com^", "||microsoft.com^", "||apple.com^", "||cloudflare.com^":
  return true
 }
 return false
}
