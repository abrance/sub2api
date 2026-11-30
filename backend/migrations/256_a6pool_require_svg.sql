-- 上游管理：规则可选"必须支持 SVG 检测"（鹈鹕 SVG 协议检测）。
-- 默认 false，兼容已有规则。幂等。

ALTER TABLE a6_pool_rule
    ADD COLUMN IF NOT EXISTS require_svg_test BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN a6_pool_rule.require_svg_test IS '为 true 时只接受开启 SVG 协议检测（svg_test_protocol_enabled）的渠道';
