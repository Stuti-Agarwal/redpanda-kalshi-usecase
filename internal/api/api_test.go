// Handler tests with a fake Reader: bad label is 400, limit is capped, a script in an explanation is rendered escaped, CSP header present.
// Fails if validation or escaping regresses.
// No database.

package api
