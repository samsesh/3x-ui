package model

import "testing"

func TestMergeClientRecordSpeedLimits(t *testing.T) {
	for _, tt := range []struct {
		name                       string
		existingUp, incomingUp     int
		existingDown, incomingDown int
		wantUp, wantDown           int
	}{
		{"unset existing accepts incoming", 0, 100, 0, 200, 100, 200},
		{"incoming unset preserves existing", 100, 0, 200, 0, 100, 200},
		{"stricter incoming wins", 100, 50, 200, 80, 50, 80},
		{"looser incoming cannot relax", 50, 100, 80, 200, 50, 80},
		{"equal values stay", 100, 100, 200, 200, 100, 200},
		{"both unset stay unset", 0, 0, 0, 0, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			existing := ClientRecord{SpeedLimitUp: tt.existingUp, SpeedLimitDown: tt.existingDown}
			incoming := ClientRecord{SpeedLimitUp: tt.incomingUp, SpeedLimitDown: tt.incomingDown}
			MergeClientRecord(&existing, &incoming)
			if existing.SpeedLimitUp != tt.wantUp || existing.SpeedLimitDown != tt.wantDown {
				t.Fatalf("merged speed limits = %d/%d, want %d/%d",
					existing.SpeedLimitUp, existing.SpeedLimitDown, tt.wantUp, tt.wantDown)
			}
		})
	}
}

func TestClientSpeedLimitRoundTrip(t *testing.T) {
	c := Client{Email: "alice@example.com", SpeedLimitUp: 128, SpeedLimitDown: 512}
	rec := c.ToRecord()
	if rec.SpeedLimitUp != 128 || rec.SpeedLimitDown != 512 {
		t.Fatalf("ToRecord speed limits = %d/%d, want 128/512", rec.SpeedLimitUp, rec.SpeedLimitDown)
	}
	back := rec.ToClient()
	if back.SpeedLimitUp != 128 || back.SpeedLimitDown != 512 {
		t.Fatalf("ToClient speed limits = %d/%d, want 128/512", back.SpeedLimitUp, back.SpeedLimitDown)
	}
}
