-- Database-per-service on a shared Postgres instance (dev only).
CREATE USER catalog WITH PASSWORD 'catalog';
CREATE DATABASE catalog OWNER catalog;
CREATE USER blobstore WITH PASSWORD 'blobstore';
CREATE DATABASE blobstore OWNER blobstore;
