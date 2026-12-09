// Validation of an extraction against the evidence we fetched: known ids, quote is a substring of the cited item, enum values, summary present and free of forbidden words.
// Bad citations are dropped and every problem is listed for the repair prompt.
// Text is normalised for case, whitespace and unicode punctuation before matching.

package explain
