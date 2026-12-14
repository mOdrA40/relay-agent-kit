\getenv api_password API_PASSWORD
\getenv admin_password ADMIN_PASSWORD
CREATE ROLE relay_api LOGIN PASSWORD :'api_password';
CREATE ROLE relay_admin LOGIN PASSWORD :'admin_password';
CREATE ROLE relay_worker NOLOGIN;
GRANT CONNECT ON DATABASE relay TO relay_api, relay_admin;
GRANT USAGE ON SCHEMA public TO relay_api, relay_admin;
GRANT CONNECT ON DATABASE relay TO relay_worker;
GRANT USAGE ON SCHEMA public TO relay_worker;
