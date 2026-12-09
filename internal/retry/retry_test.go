// Tests attempt counting, that Permanent errors are not retried, and that a cancelled context stops the loop.
// Fails if a permanent error is retried or the cap is ignored.
// No real sleeping.

package retry
