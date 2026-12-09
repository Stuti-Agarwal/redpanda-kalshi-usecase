// Domain types for the input side: Trade and Move, with parsing and validation.
// MoveID is deterministic (ticker + window start) so replays produce the same id; InputHash covers the fields that decide the outcome.
// Types only: imports nothing from this module.

package market
