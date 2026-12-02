-- 餐桌时间线：已下单 -> 补餐时间 -> 出餐时间
-- 扩展 status 枚举以容纳两个新状态。MODIFY 可重复执行（同值幂等）。
ALTER TABLE dining_tables MODIFY COLUMN status
    ENUM('open','succeeded','failed','order_sent','supplement','serving','organizer_paid','settled','cancelled')
    NOT NULL DEFAULT 'open';
