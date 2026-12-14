\getenv api_password API_PASSWORD
\getenv admin_password ADMIN_PASSWORD
CREATE ROLE relay_api LOGIN PASSWORD :'api_password';
CREATE ROLE relay_admin LOGIN PASSWORD :'admin_password';
GRANT CONNECT ON DATABASE relay TO relay_api, relay_admin;
GRANT USAGE ON SCHEMA public TO relay_api, relay_admin;
