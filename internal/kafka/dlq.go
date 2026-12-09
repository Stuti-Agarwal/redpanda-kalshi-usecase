// Builds the dead-letter record: original key and value, plus error, attempts and source topic/partition/offset as headers.
// Pure function.
// Replay instructions are in the README.

package kafka

import (
	"strconv"

	"github.com/twmb/franz-go/pkg/kgo"
)

func dlqRecord(topic string, src *kgo.Record, err error, attempts int) *kgo.Record {
	h := func(k, v string) kgo.RecordHeader { return kgo.RecordHeader{Key: k, Value: []byte(v)} }
	return &kgo.Record{
		Topic: topic, Key: src.Key, Value: src.Value,
		Headers: []kgo.RecordHeader{
			h("error", err.Error()),
			h("attempts", strconv.Itoa(attempts)),
			h("source_topic", src.Topic),
			h("source_partition", strconv.Itoa(int(src.Partition))),
			h("source_offset", strconv.FormatInt(src.Offset, 10)),
		},
	}
}
