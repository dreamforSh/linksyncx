-- LinkSyncX: re-drop the platform CHECK constraints after the fork platform migrations.
--
-- 上游 242_drop_platform_check_constraints.sql 改由应用层平台清单
-- （internal/domain/platforms.go）校验平台，删除了下面两个 CHECK 约束。但迁移按文件名
-- 排序执行，全新安装时本 fork 的 255_perplexity_platform / 259_codebuddy_platform /
-- 260_command_code_platform 排在 242 之后，又把约束加了回来（且不含 typesafe、cline 等
-- 上游新平台）。这里在它们之后再次删除，使全新安装与存量库收敛到同一状态。
--
-- channel_monitors / channel_monitor_request_templates 的 provider CHECK 表示渠道监控已
-- 实现的探测能力，与上游一致保留不动。DROP ... IF EXISTS 保证可重入。

ALTER TABLE user_platform_quotas
    DROP CONSTRAINT IF EXISTS user_platform_quotas_platform_check;

ALTER TABLE composite_model_routes
    DROP CONSTRAINT IF EXISTS composite_model_routes_target_platform_check;
