// HTTP handlers: JSON list and detail under /api/findings, the queue page and the finding page.
// Validates label, status, id and limit; sets CSP and other security headers; recovers from panics.
// Depends on a two-method Reader interface.

package api
