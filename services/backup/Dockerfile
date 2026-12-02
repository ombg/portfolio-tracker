# Nightly backups (D-18): the postgres image has pg_dump and pg_restore of the server's version, and tzdata.
FROM postgres:16
COPY backup.sh /usr/local/bin/backup
ENTRYPOINT ["backup"]
CMD ["schedule"]
