# Postgres init script: applies schema.sql, then creates the three least-privilege roles with passwords from env.
# connect_rw may write findings and connect_cursor; worker_ro and api_ro may only SELECT findings.
# Runs once, on first start of the data volume.
