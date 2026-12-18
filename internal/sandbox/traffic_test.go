package sandbox

import "testing"

func TestRecordSSHCountsAsInboundSSH(t *testing.T) {
	r := &TrafficRecorder{pending: map[minuteKey]*trafficCount{}}
	r.RecordSSH("ten", "sbx_1")
	r.RecordSSH("ten", "sbx_1")
	r.RecordSSH("ten", "") // no sandbox: ignored

	var count int64
	for k, v := range r.pending {
		if k.trafficKey == (trafficKey{"ten", "sbx_1", TrafficInbound, TrafficTargetSSH, "2xx"}) {
			count += v.count
		}
	}
	if count != 2 {
		t.Fatalf("ssh count = %d, want 2", count)
	}

	var nilRec *TrafficRecorder
	nilRec.RecordSSH("ten", "sbx_1") // a proxy without a recorder must not panic
}
