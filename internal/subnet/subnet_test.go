package subnet

import "testing"

func TestParseExpr(t *testing.T) {
	tests := []struct {
		expr      string
		bcast     bool
		wantCount int
		wantFirst string
		wantLast  string
		wantErr   bool
	}{
		{"192.168.10.5", false, 1, "192.168.10.5", "192.168.10.5", false},
		{"192.168.10.0/24", false, 254, "192.168.10.1", "192.168.10.254", false},
		{"192.168.10.0/24", true, 255, "192.168.10.1", "192.168.10.255", false},
		{"10.0.1.10-20", false, 11, "10.0.1.10", "10.0.1.20", false},
		{"10.0.1.250-10.0.2.5", false, 12, "10.0.1.250", "10.0.2.5", false},
		{"192.168.1.1, 192.168.1.2-4", false, 4, "192.168.1.1", "192.168.1.4", false},
		{"10.0.0.0/8", false, 0, "", "", true},
		{"192.168.1.10-5", false, 0, "", "", true},
	}

	for _, tc := range tests {
		got, err := ParseExpr(tc.expr, tc.bcast)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseExpr(%q) expected error, got %d addrs", tc.expr, len(got))
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseExpr(%q) unexpected error: %v", tc.expr, err)
			continue
		}
		if len(got) != tc.wantCount {
			t.Errorf("ParseExpr(%q) len=%d, want %d", tc.expr, len(got), tc.wantCount)
			continue
		}
		if got[0].String() != tc.wantFirst || got[len(got)-1].String() != tc.wantLast {
			t.Errorf("ParseExpr(%q) range=[%s..%s], want [%s..%s]",
				tc.expr, got[0], got[len(got)-1], tc.wantFirst, tc.wantLast)
		}
	}
}

func TestIncrementIP(t *testing.T) {
	got, err := IncrementIP("192.168.0.254", 3)
	if err != nil {
		t.Fatalf("IncrementIP failed: %v", err)
	}
	if got != "192.168.1.1" {
		t.Fatalf("IncrementIP got %q, want 192.168.1.1", got)
	}
}
