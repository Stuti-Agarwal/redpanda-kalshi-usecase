# seed/

JSON cannot hold comments, so the files are described here.

- `stations.json`: series ticker to NWS station id for the weather markets the demo knows (for example KXHIGHNY to KNYC). Used only to pick which public observations to fetch; an unknown series falls back to news.
- The Kalshi shapes used by `cmd/stub` copy the real samples recorded in the design notes.
