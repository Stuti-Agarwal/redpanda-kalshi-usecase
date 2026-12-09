# seed/

JSON cannot hold comments, so the files are described here.

- `stations.json`: series ticker to NWS station id for the weather markets the demo knows (for example KXHIGHNY to KNYC). Used only to pick which public observations to fetch; an unknown series falls back to news.
- `bench_cases.json`: a handful of moves with a market and evidence items, in the shape the worker builds, for `cmd/bench`. They carry no expected labels yet: labelling is the author's call.
- The Kalshi shapes used by `cmd/stub` copy the real samples recorded in the design notes.
