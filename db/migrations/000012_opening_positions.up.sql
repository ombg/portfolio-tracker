-- M8 #43: opening positions (D-24, D-31, D-44). An opening-positions CSV is staged as a batch of kind 'opening' and
-- committed as TRANSFER_IN rows with origin 'opening_balance'; re-importing an account's file voids its earlier
-- opening rows (corrections, D-7) instead of changing them.
ALTER TABLE imports.import_batches DROP CONSTRAINT import_batches_kind_check;
ALTER TABLE imports.import_batches
    ADD CONSTRAINT import_batches_kind_check CHECK (kind IN ('activities', 'snapshot', 'opening'));
