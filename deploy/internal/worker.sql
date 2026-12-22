-- Only executed by initdb on a fresh, isolated internal database.
\getenv password INTERNAL_WORKER_PASSWORD
ALTER ROLE relay_worker LOGIN PASSWORD :'password';
