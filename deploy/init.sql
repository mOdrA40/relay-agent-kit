\getenv password MIGRATION_PASSWORD
CREATE ROLE relay_migrate LOGIN PASSWORD :'password';
GRANT CONNECT ON DATABASE relay TO relay_migrate;
GRANT USAGE, CREATE ON SCHEMA public TO relay_migrate;
