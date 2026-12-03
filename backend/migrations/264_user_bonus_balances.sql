-- LinkSyncX: 通用余额 + 渠道专用赠送余额。
--
-- users.balance 继续作为「通用余额」，任何渠道都可用。赠送余额按笔记录在
-- user_bonus_balances，每笔绑定一个使用范围：
--   channel  : scope_id = channels.id，只能用于该渠道下分组的消费
--   group    : scope_id = groups.id，只能用于该分组的消费
--   platform : platform = 平台标识，只能用于该平台分组的消费
-- 可选 expires_at。扣费时先扣请求所属范围内可用的赠送余额（先到期的先扣），
-- 不够再扣通用余额。remaining 受 CHECK 约束，任何并发写入都不可能把它扣成负数。
--
-- scope_id 不加外键：渠道是硬删除、分组是软删除，范围对象消失后这笔赠送余额
-- 只是不再匹配任何请求，余额与流水保留以便对账。

CREATE TABLE IF NOT EXISTS user_bonus_balances (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope_type  VARCHAR(20)   NOT NULL,
    scope_id    BIGINT,
    platform    VARCHAR(50),
    amount      DECIMAL(20,8) NOT NULL,
    remaining   DECIMAL(20,8) NOT NULL,
    expires_at  TIMESTAMPTZ,
    source      VARCHAR(20)   NOT NULL DEFAULT 'admin',
    source_ref  VARCHAR(64),
    notes       TEXT,
    created_by  BIGINT,
    revoked_at  TIMESTAMPTZ,
    expired_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    CONSTRAINT user_bonus_balances_amount_positive CHECK (amount > 0),
    CONSTRAINT user_bonus_balances_remaining_range CHECK (remaining >= 0 AND remaining <= amount),
    CONSTRAINT user_bonus_balances_scope_check CHECK (
        (scope_type IN ('channel', 'group') AND scope_id IS NOT NULL AND scope_id > 0 AND platform IS NULL)
        OR (scope_type = 'platform' AND scope_id IS NULL AND platform IS NOT NULL AND platform <> '')
    ),
    CONSTRAINT user_bonus_balances_source_check CHECK (source IN ('admin', 'redeem', 'promo', 'activity'))
);

-- 扣费与资格判断只看仍有余额的记录。
CREATE INDEX IF NOT EXISTS idx_user_bonus_balances_user_active
    ON user_bonus_balances (user_id)
    WHERE remaining > 0;

-- 到期清理扫描。
CREATE INDEX IF NOT EXISTS idx_user_bonus_balances_expiring
    ON user_bonus_balances (expires_at)
    WHERE remaining > 0 AND expires_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_user_bonus_balances_user_created
    ON user_bonus_balances (user_id, created_at DESC);

-- 赠送余额流水：发放 / 消费 / 扣回 / 到期。amount 为带符号的变动额（发放为正，其余为负）。
-- 消费流水按「请求 × 赠送记录」逐条写入，request_id + api_key_id 与 usage_logs 对应，
-- 用量记录据此标明每笔请求中赠送余额支付的部分。
CREATE TABLE IF NOT EXISTS user_bonus_balance_logs (
    id               BIGSERIAL PRIMARY KEY,
    user_id          BIGINT        NOT NULL,
    bonus_balance_id BIGINT        NOT NULL REFERENCES user_bonus_balances(id) ON DELETE CASCADE,
    type             VARCHAR(20)   NOT NULL,
    amount           DECIMAL(20,8) NOT NULL,
    remaining_after  DECIMAL(20,8) NOT NULL,
    request_id       VARCHAR(255),
    api_key_id       BIGINT,
    operator_id      BIGINT,
    notes            TEXT,
    created_at       TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
    CONSTRAINT user_bonus_balance_logs_type_check CHECK (type IN ('grant', 'consume', 'revoke', 'expire'))
);

CREATE INDEX IF NOT EXISTS idx_user_bonus_balance_logs_user_created
    ON user_bonus_balance_logs (user_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_user_bonus_balance_logs_balance_created
    ON user_bonus_balance_logs (bonus_balance_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_user_bonus_balance_logs_request
    ON user_bonus_balance_logs (request_id, api_key_id)
    WHERE request_id IS NOT NULL;

-- 兑换码：新类型 bonus_balance 发放为赠送余额；value 为金额，validity_days 为有效天数（<=0 表示不过期）。
ALTER TABLE redeem_codes ADD COLUMN IF NOT EXISTS bonus_scope_type VARCHAR(20);
ALTER TABLE redeem_codes ADD COLUMN IF NOT EXISTS bonus_scope_id BIGINT;
ALTER TABLE redeem_codes ADD COLUMN IF NOT EXISTS bonus_platform VARCHAR(50);

-- 优惠码（注册活动）：bonus_scope_type 为空时沿用旧语义加到通用余额，否则发放为对应范围的赠送余额。
ALTER TABLE promo_codes ADD COLUMN IF NOT EXISTS bonus_scope_type VARCHAR(20);
ALTER TABLE promo_codes ADD COLUMN IF NOT EXISTS bonus_scope_id BIGINT;
ALTER TABLE promo_codes ADD COLUMN IF NOT EXISTS bonus_platform VARCHAR(50);
ALTER TABLE promo_codes ADD COLUMN IF NOT EXISTS bonus_validity_days INT NOT NULL DEFAULT 0;
