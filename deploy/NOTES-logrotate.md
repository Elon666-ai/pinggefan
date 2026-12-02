# /etc/logrotate.d/dishbot
#
# 程序自身已按 10MB 切分（dishbot.log -> dishbot-YYYYMMDD-HHMMSS.log）
# 并只保留最新 30 个归档，磁盘占用已受控（上限约 300MB）。
#
# 因此这里不配置 logrotate：再叠一层轮转反而会与程序的切分逻辑冲突
# （logrotate 重命名 dishbot.log 后，程序仍持有旧 inode 继续写入，
# 日志会写进一个已被改名的文件里，除非用 copytruncate，而那又可能
# 在截断瞬间丢日志）。
#
# 如需进一步压缩归档以省空间，可用一条 cron 代替：
#   find /opt/dishbot/logs -name 'dishbot-*.log' -mtime +7 -exec gzip {} \;
#
# 保留此文件仅作说明，不要放进 /etc/logrotate.d/
