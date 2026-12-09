// Prompt text and JSON schemas for the route and extract steps, and the prompt version constant.
// Untrusted text is sanitised and wrapped in delimiters it cannot close.
// Changing a prompt means bumping PromptVersion so findings are recomputed.

package explain
