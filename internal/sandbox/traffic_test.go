package sandbox

import "testing"

func TestRecordSSHCountsAsInboundSSH(t *testing.T) {
	r := &TrafficRecorder{pending: map[trafficKey]*trafficCount{}}
	r.RecordSSH("ten", "sbx_1")
	r.RecordSSH("ten", "sbx_1")
	r.RecordSSH("ten", "") // no sandbox: ignored

	if len(r.pending) != 1 {
		t.Fatalf("pending = %d keys, want 1", len(r.pending))
	}
	c := r.pending[trafficKey{"ten", "sbx_1", TrafficInbound, TrafficTargetSSH, "2xx"}]
	if c == nil || c.count != 2 {
		t.Fatalf("ssh count = %+v, want 2", c)
	}

	var nilRec *TrafficRecorder
	nilRec.RecordSSH("ten", "sbx_1") // a proxy without a recorder must not panic
}
