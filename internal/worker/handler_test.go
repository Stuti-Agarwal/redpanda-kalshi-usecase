// Tests the record-to-record mapping: key, version from offset, skip yields no output, bad input is permanent.
// Fails if the glue changes the contract with the sink.
// Uses a fake pipeline dependency set.

package worker
