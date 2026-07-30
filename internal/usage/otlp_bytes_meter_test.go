package usage

import (
	"testing"
	"time"
)

func TestProcessedBytesMeterAccumulatesAndDrains(t *testing.T) {
	m.AddIngestBytes("t1", 100)
	m.AddIngestBytes("t1", 50)
	m.AddIngestBytes("t2", 200)

	var nilMeter *ProcessedBytesMeter

}
