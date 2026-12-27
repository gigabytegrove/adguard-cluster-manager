package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSyncPolicyHistory(t *testing.T) {
	d, e := Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if e = d.SaveSync(&SyncTx{ID: "1", Node: "a", PolicyID: "kids", Started: 10}); e != nil {
		t.Fatal(e)
	}
	l, e := d.SyncList(context.Background(), 0, 100)
	if e != nil || len(l) != 1 || l[0].PolicyID != "kids" {
		t.Fatalf("%+v %v", l, e)
	}
	tx, e := d.SyncGet(context.Background(), "1")
	if e != nil || tx.PolicyID != "kids" {
		t.Fatalf("%+v %v", tx, e)
	}
	if e = d.SaveSync(&SyncTx{ID: "1", Node: "a", PolicyID: "kids", Started: 10, Ended: 11}); e != nil {
		t.Fatal(e)
	}
}
