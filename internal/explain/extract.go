// Extraction step: the model cites evidence ids with quotes and writes a summary; invalid output is retried at most twice with the errors appended.
// Returns ErrInvalidOutput when the cap is reached.
// The evidence order can be reversed for the verify pass.

package explain
