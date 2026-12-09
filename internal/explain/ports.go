// The four small interfaces the workflow needs: LLM, Markets, Evidence, Seen.
// They use only primitives and market types, so adapters never import this package.
// Fakes of these drive every pipeline test.

package explain
