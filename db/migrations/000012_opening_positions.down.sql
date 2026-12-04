ALTER TABLE imports.import_batches DROP CONSTRAINT import_batches_kind_check;
ALTER TABLE imports.import_batches
    ADD CONSTRAINT import_batches_kind_check CHECK (kind IN ('activities', 'snapshot'));
