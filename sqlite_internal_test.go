package postkeep

import (
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func TestSQLiteOptionsMapping(t *testing.T) {
	tests := []struct {
		name string
		opts []SQLiteOption
		want sqlite.Options
	}{
		{name: "none keeps driver defaults", want: sqlite.Options{}},
		{name: "nil option is ignored", opts: []SQLiteOption{nil}, want: sqlite.Options{}},
		{
			name: "all options",
			opts: []SQLiteOption{
				WithMaxBodyBytes(2048),
				WithMaxHeaderBytes(512),
				WithSQLiteBusyTimeout(3 * time.Second),
				WithSQLiteReadConns(7),
			},
			want: sqlite.Options{MaxBodyBytes: 2048, MaxHeaderBytes: 512, BusyTimeout: 3 * time.Second, ReadConns: 7},
		},
		{
			name: "negative caps disable",
			opts: []SQLiteOption{WithMaxBodyBytes(-1), WithMaxHeaderBytes(-1)},
			want: sqlite.Options{MaxBodyBytes: -1, MaxHeaderBytes: -1},
		},
		{
			name: "later option wins",
			opts: []SQLiteOption{WithSQLiteReadConns(2), WithSQLiteReadConns(9)},
			want: sqlite.Options{ReadConns: 9},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cfg sqliteConfig
			for _, opt := range tc.opts {
				if opt != nil {
					opt(&cfg)
				}
			}
			got := cfg.options()
			if got.Now != nil {
				t.Fatalf("Now must stay unset, got non-nil")
			}
			if got.MaxBodyBytes != tc.want.MaxBodyBytes || got.MaxHeaderBytes != tc.want.MaxHeaderBytes ||
				got.BusyTimeout != tc.want.BusyTimeout || got.ReadConns != tc.want.ReadConns {
				t.Fatalf("options = %+v, want %+v", got, tc.want)
			}
		})
	}
}
