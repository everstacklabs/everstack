-- Keep expiry on rollback. An older gateway ignores the column, so expired
-- keys work again until the newer gateway returns; dropping the column would
-- also lose every expiry for good.
SELECT 1;
