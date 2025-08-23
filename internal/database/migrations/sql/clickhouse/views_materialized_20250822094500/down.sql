-- Drop MVs and rollup tables and views
DROP VIEW IF EXISTS everstack.api_key_usage_view;
DROP VIEW IF EXISTS everstack.model_usage_stats_view;
DROP VIEW IF EXISTS everstack.load_balancer_stats_view;
DROP TABLE IF EXISTS everstack.mv_api_key_usage_hourly;
DROP TABLE IF EXISTS everstack.mv_lb_hourly;
DROP TABLE IF EXISTS everstack.mv_model_usage_hourly;
DROP TABLE IF EXISTS everstack.chat_sessions;
DROP VIEW IF EXISTS everstack.mv_api_key_usage_hourly_mv;
DROP VIEW IF EXISTS everstack.mv_lb_hourly_mv;
DROP VIEW IF EXISTS everstack.mv_model_usage_hourly_mv;
DROP VIEW IF EXISTS everstack.mv_chat_sessions;


