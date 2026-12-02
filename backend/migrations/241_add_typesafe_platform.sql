-- Add TypeSafe (Jev System One) as a first-class platform.
--
-- 1. user_platform_quotas.platform CHECK
-- 2. composite_model_routes.target_platform CHECK
--
-- TypeSafe 不是对话模型，不进入渠道监控 provider，因此 channel_monitors /
-- channel_monitor_request_templates 的约束保持不变。
--
-- Runs after 238_opencode_go_platform.sql. DROP ... IF EXISTS 保证可重入；
-- 新约束是 238 的超集，存量行瞬时校验通过。
--
-- LinkSyncX：本 fork 在合并上游前已通过 255/259/260 登记 perplexity / codebuddy /
-- command_code，存量库可能已有这些平台的行，因此约束列表必须同时包含它们，否则
-- ADD CONSTRAINT 校验失败、升级中断。上游原版 checksum 见 migrations_runner.go 的兼容规则。

ALTER TABLE user_platform_quotas
    DROP CONSTRAINT IF EXISTS user_platform_quotas_platform_check;

ALTER TABLE user_platform_quotas
    ADD CONSTRAINT user_platform_quotas_platform_check
    CHECK (platform IN ('anthropic', 'openai', 'gemini', 'antigravity', 'grok',
                        'perplexity', 'codebuddy', 'kimi', 'zhipu', 'deepseek',
                        'minimax', 'opencode_go', 'command_code', 'typesafe'));

ALTER TABLE composite_model_routes
    DROP CONSTRAINT IF EXISTS composite_model_routes_target_platform_check;

ALTER TABLE composite_model_routes
    ADD CONSTRAINT composite_model_routes_target_platform_check
    CHECK (target_platform IN ('anthropic', 'openai', 'gemini', 'antigravity', 'grok',
                               'perplexity', 'codebuddy', 'kimi', 'zhipu', 'deepseek',
                               'minimax', 'opencode_go', 'command_code', 'typesafe'));
