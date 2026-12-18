# 备份恢复演练手册

建议在每次升级前、以及至少每季度一次按本手册做恢复演练。演练使用独立目录和独立端口，不触碰生产库，也不会触发真实推送。

## 0. 需要准备的文件

| 文件/目录 | 来源 | 说明 |
| --- | --- | --- |
| `maintenance-reminder` | 发布包 | 与生产相同版本的二进制 |
| `config.yaml` | 生产配置副本 | 演练时修改 `listen`、`database` 为演练目录 |
| `maintenance.key` | 生产配置同目录（或 `secret_key_file` / `MAINTENANCE_SECRET_KEY`） | 用于解密备份里的推送令牌；**必须与数据库分开保管** |
| 备份文件 | 网页「系统设置 → 数据备份与恢复」 | 推荐加密 `.mrbak`；明文 `.json` 也可 |

> 丢失 `maintenance.key` 后，数据库里的推送令牌无法解密，需要重新录入令牌；没有 `maintenance.key` 的演练只能验证数据表，不能验证令牌是否仍可用。

## 1. 导出备份

1. 管理员登录生产网页 →「系统设置 → 数据备份与恢复」。
2. 填写至少 8 位的备份密码，点击「下载加密备份」，得到 `维保备份-YYYYMMDD-HHMMSS.mrbak`。
3. 将文件复制到另一台机器或网盘。密码通过另一个渠道保存，不要与备份文件放在一起。

## 2. 在隔离目录启动演练实例

```sh
mkdir -p /tmp/restore-drill && cd /tmp/restore-drill
cp /path/to/maintenance-reminder .
cp /path/to/maintenance.key . && chmod 600 maintenance.key
cp /path/to/config.yaml ./config.yaml
```

修改演练 `config.yaml`：

```yaml
http:
  listen: "127.0.0.1:21080"
database: drill.db
```

启动（确认 `http.listen` 不是生产端口，且演练目录里没有生产数据库）：

```sh
./maintenance-reminder -config config.yaml -check-config
./maintenance-reminder -config config.yaml
```

首次启动在空目录会自动迁移出空库，并在终端提示当前没有管理员账号；按提示创建临时管理员，或直接跳过初始化后在网页用生产管理员账号恢复（恢复后账号来自备份）。

> 更稳妥的做法：先在演练实例登录临时管理员，再执行恢复；覆盖恢复完成后使用备份中的账号登录。

## 3. 验证备份文件

1. 登录 `http://127.0.0.1:21080` →「系统设置 → 数据备份与恢复」。
2. 选择 `.mrbak` 文件，输入备份密码。服务端会先解密并校验 SHA-256，弹窗显示备份时间、导出账号和每张表的记录数。
3. 核对记录数是否与导出时一致；选择「覆盖恢复」并输入确认词「清空并恢复」。
4. 检查：
   - 能使用备份中的管理员账号登录；
   - 项目、设备、维保金额、策略、模板、令牌数量与生产一致；
   - 打开「通知策略」确认触发时间、模板渲染正常；
   - 「系统设置 → 运行状态」中数据库版本、队列状态正常；
   - 令牌掩码存在且测试推送前先确认不会连到真实 PushPlus（演练环境可清空令牌或断网）。
5. 覆盖恢复前系统会在演练目录的 `backups/` 下自动保存一份当前数据快照（权限 0600），可用于再次恢复演练。

## 4. 坏文件与口令错误演练

- 错误密码：应提示「密码错误」，数据库不应变化。
- 截断或改动过一字节的 `.mrbak` / `.json`：应被拒绝（校验失败或密码错误），现有数据保持不变。
- 非本系统文件：应提示不是本系统导出的备份文件。

## 5. 生产灾难恢复

1. 停止服务（避免双实例和重复推送）：

   ```sh
   systemctl stop maintenance-reminder   # 或宝塔/进程守护管理器中停止
   ```

2. 备份现场：把现有 `maintenance.db`、`config.yaml`、`maintenance.key` 复制到安全位置。
3. 启动新版本程序并登录网页（若数据库损坏无法启动，可先移走损坏的 `maintenance.db` 让程序重建空库并完成初始化）。
4. 在「系统设置 → 数据备份与恢复」导入最近的 `.mrbak` 或 `.json`。覆盖恢复前系统会自动生成 `backups/` 快照。
5. 确认令牌可用后，检查 `scheduler.last_scan_date` 或等待下一次扫描；如恢复的是旧库，注意停机期间错过的触发会按 `reminder_catch_up_window` 补发一次。
6. 恢复完成后确认日志中无持续失败，观察「运行状态」面板的 outbox 队列。

## 6. 本地命令行辅助检查

```sh
./maintenance-reminder -version
./maintenance-reminder -config config.yaml -check-config
# 数据库权限应为 0600，主密钥文件应为 0600
ls -l maintenance.db maintenance.key backups/
```

如果 `-check-config` 失败，先修正配置或证书路径再启动，避免服务启动后才报错。
