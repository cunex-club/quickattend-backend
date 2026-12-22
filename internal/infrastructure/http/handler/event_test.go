package handler

import "testing"

func TestDecodeQRCodeParam(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "encodeURIComponent output is decoded", raw: "a%2Bb%3D%2Fc", want: "a+b=/c"},
		{name: "url-safe value is unchanged", raw: "abc-123_XYZ.~", want: "abc-123_XYZ.~"},
		{name: "plus sign stays a plus sign", raw: "a+b", want: "a+b"},
		{name: "malformed escape is rejected", raw: "bad%zz", wantErr: true},
		{name: "truncated escape is rejected", raw: "bad%2", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeQRCodeParam(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("decodeQRCodeParam(%q) = %q, want error", tt.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeQRCodeParam(%q) unexpected error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("decodeQRCodeParam(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}
