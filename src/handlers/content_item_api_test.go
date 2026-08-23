package handlers

import (
	"errors"
	"testing"
)

func TestContentItemShouldNegativeCacheOnlyNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "not found", err: errors.New("error from api: not found, GET, content-item"), want: true},
		{name: "content item not found", err: errors.New("content item not found"), want: true},
		{name: "timeout", err: errors.New("error getting api: context deadline exceeded"), want: false},
		{name: "wrong real ip", err: errors.New("Internal server error. Wrong real ip passed."), want: false},
		{name: "server error", err: errors.New("error from api: internal server error, GET, content-item"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := contentItemShouldNegativeCache(tt.err); got != tt.want {
				t.Fatalf("contentItemShouldNegativeCache() = %v, want %v", got, tt.want)
			}
		})
	}
}
