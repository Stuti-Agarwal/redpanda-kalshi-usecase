// The workflow for one move: seen-skip, market fetch, near-close stop, route, evidence fetch, extract with repair, decide, confidence, publish / verify / review.
// Infrastructure errors are returned (retry, then DLQ); invalid model output becomes a finding with status extraction_failed.
// Pure orchestration over the ports.

package explain
