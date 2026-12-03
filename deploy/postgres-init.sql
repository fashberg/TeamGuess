-- App role without superuser/owner rights, so row-level security applies to it.
CREATE ROLE teamguess_app LOGIN PASSWORD 'teamguess_app';
GRANT CONNECT ON DATABASE teamguess TO teamguess_app;
