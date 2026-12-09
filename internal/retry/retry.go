// Exponential backoff with jitter that stops on context cancel or on an error marked Permanent.
// Used by the consumer around the handler and by nothing that already retries itself.
// Standard library only.

package retry
