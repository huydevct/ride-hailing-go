-- The postgis image installs PostGIS into POSTGRES_DB's public schema. Our
-- databases are created empty instead; the first migration installs PostGIS
-- into the "extensions" schema (see database/migrations).
CREATE DATABASE ride_hailing;
CREATE DATABASE ride_hailing_test;
