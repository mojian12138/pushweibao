# 验证结果记录

基线提交：`108b164 feat: 完善项目信息、厂商预设与导入模板项目字段`  
验证日期：2026-12-16  
环境：Go 1.24.6，Linux amd64，SQLite 纯 Go 驱动，`CGO_ENABLED=0`。  
所有命令均在 `/home/kanbl/projects/pushweibao` 下执行，环境变量：

```sh
export PATH=/home/kanbl/tools/go/bin:$PATH
export GOMODCACHE=/home/kanbl/tools/gomodcache
export GOCACHE=/home/kanbl/tools/gocache
export GOPROXY=https://goproxy.cn,direct
export GOSUMDB=off
```

## 1. 本阶段改动与修复

### 行为/健壮性修复

1. **Cron `@every` 边界**（`internal/cron/cron.go`）
   - 超过 24 小时的 `@every` 明确报错，不再被截断成 5 字段 `*/N` 而悄悄变成每天触发。
   - `@every 24h` 映射为 `0 0 * * *`（每天 00:00）。
   - `Next` 搜索上限由 5 年改为 400 年，覆盖公历 400 年周期和 2096→2104 的跳世纪闰日。
2. **`FlexID` 严格解析**（`internal/httpapi/data.go`）
   - 使用 `json.Decoder.UseNumber` + `strconv.ParseInt`，拒绝小数、指数、溢出和非数字，避免浮点截断后指向错误项目。
3. **预览接口校验明细项模板**（`internal/httpapi/preview.go`）
   - 三个预览入口对 `item` 模板调用 `ValidateItem`，未知占位符提前拒绝。
4. **导入金额/排序**（`internal/httpapi/import.go`）
   - `parseImportAmount` 拒绝 `NaN`/`Inf`。
   - `parseImportCosts` 对同序号列按列名二次排序，消除 map 遍历顺序带来的不确定性。
5. **表头归一化**（`internal/importexport/xlsx.go`）
   - 写成属性测试时发现 `***厂商***` 尾部星号不会被去除；改为同时去除首尾空白与首尾 `★☆*`，保持幂等，列名内部 `*` 保留。
6. **设备备注裁剪**（`internal/httpapi/data.go`）
   - `validateDevice` 对 `Notes` 做 `TrimSpace`，与属性测试和其它文本字段保持一致。
7. **导入项目缓存**（`internal/httpapi/import.go`）
   - 同一导入中按项目名缓存 id 与合并后的资料，只在事务结束前 flush 一次，减少同项目多行重复查询/更新。
8. **调度扫描单事务**（`internal/scheduler/scheduler.go`）
   - 收件人/令牌解析仍在事务外完成（单连接 SQLite 不能在事务持有时再读库）；扫描产生的所有出站消息和 `scheduler.last_scan_date` 在同一事务提交，预编译一次 INSERT。
9. **迁移 008 索引**（`internal/db/migrations/008_indexes.sql`）
   - 新增 `idx_projects_name`、`idx_attempts_outbox`。
10. **Markdown 危险标签正则预编译**（`internal/template/markdown.go`）
    - 7 类标签的成对/单个正则改为包级预编译，避免每次 HTML 预览重复编译 14 个正则。
11. **死代码清理**（`internal/scheduler/scheduler.go`）
    - 删除未被引用的 `renderItem`、重复的 `DefaultItemTemplate` 常量（`httpapi` 中仍在使用的同名常量保留）以及悬空的 `renderMilestoneTitle` 注释，共 28 行。

### 新增测试与文档

- 新增/补充回归测试：`TestScheduleControlsReadTheirValues`、`TestScanDelayAlignsToMinuteBoundary`、`TestLookupIndexesExist`、`TestDeletingAProjectKeepsItsDevices`。
- 新增 5 个基准文件，共 27 个 Benchmark（`bench_test.go` × 5 个包）。
- 新增 8 个 `Fuzz*` 与对应属性测试：`property_test.go` × 5 个包，以及 `internal/httpapi/property_test.go` 中的属性测试组。
- 新增 `docs/INVARIANTS.md`（不变量与验证边界）和本文件。

## 2. 测试、静态检查与覆盖率

### 最终命令结果

```sh
go test ./... -cover
go vet ./...
```

- `go test ./... -cover`：全部包通过。
- `go vet ./...`：无输出、退出码 0。
- 测试函数数量：基线 178 个 `Test*`，当前 204 个 `Test*`（+26）；另有 8 个 `Fuzz*`、27 个 `Benchmark*`。
- 未安装 `staticcheck`、`deadcode`、`golangci-lint`，未运行这些外部工具。

### 覆盖率变化（语句覆盖率）

| 包 | 基线 | 现在 | 变化 |
| --- | ---: | ---: | ---: |
| cmd/maintenance-reminder | 41.2% | 41.2% | — |
| internal/auth | 83.3% | 83.3% | — |
| internal/config | 74.1% | 74.1% | — |
| internal/cron | 78.1% | 88.7% | +10.6 |
| internal/db | 74.3% | 74.3% | — |
| internal/httpapi | 61.9% | 63.7% | +1.8 |
| internal/importexport | 89.7% | 90.1% | +0.4 |
| internal/push | 63.7% | 63.7% | — |
| internal/scheduler | 77.9% | 80.9% | +3.0 |
| internal/template | 73.7% | 84.6% | +10.9 |
| internal/systemlog | 0% | 0% | — |
| web | 0% | 0% | — |

说明：`db` 新增了索引与删除项目测试，但因 `db.Open`/迁移路径整体语句占比未变，四舍五入后覆盖率不变；`systemlog`、`web` 无 Go 测试或无可统计测试。

## 3. 属性测试与 Fuzz 结果

所有 fuzz 均为短时运行，只能说明该时间段内未发现反例，**不是证明**。

| Fuzz 目标 | 包 | 运行时间 | 执行次数（末次统计） | 结果/说明 |
| --- | --- | ---: | ---: | --- |
| `FuzzParseFlexibleDate` | httpapi | 4s | 55,117 | PASS：解析成功必为零点、规范形可往返 |
| `FuzzFlexIDUnmarshalJSON` | httpapi | 4s | 75,383 | PASS：可解码值编码后可往返 |
| `FuzzParseBackup` | httpapi | 4s | 87,866 | PASS：只接受 `backupFormat` 且返回非 nil bundle |
| `FuzzMarkdownSafety` | template | 4s | 236,144 | PASS：四种输出均不含七类危险标签 |
| `FuzzParse` | cron | 4s | 769,432 | PASS：可解析表达式的 `Next(from)` 必晚于 `from` 且 `Matches` |
| `FuzzReadXLSX` | importexport | 4s | 47,097 | PASS：任意字节无 panic |
| `FuzzRemaining` | scheduler | 4s | 163,532 | PASS：对称输入结果互为相反数 |
| `FuzzNormalizeHeader` | importexport | 首轮 <1s，修正后 4s | 474,449 | 首轮发现测试断言过强：列名内部 `*`（输入 `0*0`）并非模板装饰，不应删除；将断言改为"首尾无空白/标记且幂等"后复跑 PASS，生产语义未放宽 |

合计执行约 190 万次变异输入，修正后的全部 fuzz 种子与语料均通过。

额外属性测试（非 fuzz 部分）：

- `TestCentsOfAmountProperty`：3,000 组随机金额 + 边界值，覆盖元↔分往返及 NaN/Inf/负数/三位小数拒绝。
- `TestMaintenanceTotalIsExactSum`：200 轮随机 1..100 条金额，校验整数分求和及序号/备注规范化。
- `TestParseFlexibleDateProperty`：500 个随机日期 × 4 种格式。
- `TestFlexIDUnmarshalJSONProperty`：300+ 随机 64 位整数、数字与字符串两种编码。
- `TestValidateDeviceProperty`：300 轮随机设备字段规范化 + 9 种非法输入拒绝。
- `TestValidateMatchesKnownAnywhere`：8 个占位符两两组合 × 3 类型 × 标题/正文。
- `TestNextMatchesAndIsImmediateProperty` / `TestNextAgreesWithMinuteByMinuteScan`：19 个 cron 表达式 × 多起点，`Next` 与逐分钟扫描一致。
- `TestNormalizeHeaderProperty` / `TestReadXLSXHeaderDetectionAndTrimming`：列顺序随机打乱、表头带 `★`、前置标题行。
- `TestRemainingDaysProperty`：500 组随机日期差及闰年边界。

## 4. 性能基准（同机 `-benchtime 100ms -benchmem`）

命令：

```sh
go test ./internal/template ./internal/cron ./internal/importexport ./internal/scheduler ./internal/httpapi \
  -run '^$' -bench . -benchtime 100ms -benchmem
```

微基准受机器负载影响，单次时间存在 ±5% 左右波动；下表列出有明确变化预期的项目及主要未变化项。

| Benchmark | 基线 | 现在 | 结论 |
| --- | --- | --- | --- |
| `BenchmarkImportDevices200`（httpapi） | 33.77 ms，16.80 MB，223,208 allocs | 33.39 ms，16.17 MB，203,028 allocs | 时间在噪声内；分配次数 **-9.0%**（-20,180），内存 -3.7%；项目缓存避免同项目重复查询/更新 |
| `BenchmarkScanPerDevice500`（scheduler） | 35.96 ms，6.75 MB，101,746 allocs | 29.16 ms，7.11 MB，103,276 allocs | 时间 **-18.9%**（多次运行 28.0–29.8 ms）；内存 +0.36 MB、分配 +1.5%，换取扫描写入从逐条提交变为单事务 |
| `BenchmarkRenderAsHTMLHTML500`（template） | 2.50 ms，765,272 B，748 allocs | 2.66 ms，688,722 B，42 allocs | 时间同量级；内存 -10.0%，分配 **-94.4%**（正则预编译） |
| `BenchmarkRenderMarkdown500`（template） | 2.06 ms，1,274,443 B，56,728 allocs | 2.19 ms，1,275,664 B，56,728 allocs | 在噪声内，未变 |
| `BenchmarkListDevices1000`（httpapi） | 8.32 ms，4.18 MB，91,597 allocs | 8.16 ms，3.92 MB，91,594 allocs | 在噪声内；列表 JSON 组装与分页成本仍是大头，未做结构改写 |
| `BenchmarkBackupExport`（httpapi） | 8.76 ms，4.19 MB，106,947 allocs | 8.23 ms，4.19 MB，106,954 allocs | 在噪声内 |
| `BenchmarkCreateDevice` / `BenchmarkUpdateDevice` | 2.11 ms / 1.97 ms | 2.14 ms / 1.94 ms | 在噪声内 |
| `BenchmarkParse`（cron） | 935.9 ns，1,544 B，18 allocs | 943.9 ns，1,544 B，18 allocs | 在噪声内 |
| `BenchmarkWriteDeviceTemplate` | 3.94 ms，16,124 allocs | 3.66 ms，16,128 allocs | 在噪声内 |
| `BenchmarkScanWindow500` | 5.59 ms | 5.62 ms | 在噪声内 |

未对 `BenchmarkListDevices1000` 和 `BenchmarkBackupExport` 做猜测性重写：基准显示收益主要不在已改路径，保留原实现避免破坏行为。

## 5. 验证强度分类

| 类别 | 内容 | 强度 |
| --- | --- | --- |
| 机器可检验测试 | 204 个 `Test*`，含历史修复回归、金额/日期/导入/模板/cron/调度/备份/认证边界 | 对已写用例是确定性检查；不覆盖未写输入 |
| 属性测试 | 固定随机种子，有限轮数（如 3,000 组金额、500 组日期） | 随机采样，不能证明全称命题 |
| Fuzz 测试 | 8 个目标，短时共约 190 万次执行 | 反例搜索；未出现崩溃或断言失败，不等于证明 |
| 书面论证 | 事务边界、单连接 SQLite 约束、外键约束、400 年公历周期等 | 供审查的结构性说明，依赖实现假设 |
| 未做部分 | Lean/TLA+ 形式化证明、真实浏览器端到端交互、全时区 DST 穷举、外部 `staticcheck/deadcode` | 明确不在本阶段验证范围内 |

## 6. 复现步骤

```sh
cd /home/kanbl/projects/pushweibao
export PATH=/home/kanbl/tools/go/bin:$PATH
export GOMODCACHE=/home/kanbl/tools/gomodcache
export GOCACHE=/home/kanbl/tools/gocache
export GOPROXY=https://goproxy.cn,direct GOSUMDB=off

go test ./... -cover
go vet ./...

# 单个 fuzz（示例，每个目标 4s）
go test ./internal/cron -run '^$' -fuzz '^FuzzParse$' -fuzztime 4s

# 微基准
go test ./internal/template ./internal/cron ./internal/importexport ./internal/scheduler ./internal/httpapi \
  -run '^$' -bench . -benchtime 100ms -benchmem
```

---

## 5. 后续阶段：负责人去重、项目信息折叠与安全导入策略

验证日期：2026-12-16。基线提交：`5be3f4f`。本阶段为界面与导入语义修正，未改动数据库 schema，未重跑性能基准。

### 改动摘要

1. **移除设备信息重复输入框**：`web/static/app.js` 删除设备区 `负责人`/`合同号` 编辑框与提交字段；负责人、合同号统一由项目信息维护。设备列表“负责人”优先显示项目负责人；调度提醒、预览、测试推送 SQL 改为 `COALESCE(NULLIF(p.owner,''),NULLIF(d.owner,''),'')`（项目优先、旧设备列兜底）。更新设备时未显式传旧字段则保留旧列不覆盖。
2. **项目信息展开/隐藏**：`选择已有项目` 和 `新增项目信息` 两种模式均增加“展开项目信息 / 隐藏项目信息”按钮与 `aria-expanded`，项目详情默认收起；已有项目展开后可继续使用“编辑项目信息”；CSS 增加 `[hidden]{display:none!important}` 防止网格样式覆盖隐藏属性。
3. **导入已有项目安全合并**：`mergeProjectInfo` 改为只补充空字段，不覆盖任何已有非空值；同一次导入中同名项目首行非空值优先；仅填项目名称不改动项目；冲突逐行写入导入结果 `warnings`（保留原值、忽略导入值），前端弹窗展示提示。导入模板移除重复的设备“负责人”“合同号”列，旧模板项目行的这两列仅在项目对应列为空时作为兜底；更新模板说明与示例。
4. **测试补充**：新增 `TestImportExistingProjectOnlyFillsBlankFieldsAndWarns`、`TestProjectOwnerTakesPrecedenceOverLegacyDeviceOwner`、`TestDevicesUsesProjectOwnerBeforeLegacyDeviceOwner`、`TestDeviceTemplateHasNoDuplicateDeviceOwnerOrContractColumns`；更新 `TestImportMergesRepeatedProjectRows`、`TestReadXLSXHeaderDetectionAndTrimming`、`TestStaticAssetsServeTheCurrentBuild`。测试函数总数 204 → 208。

### 验证结果

```sh
go test ./... -count=1 -cover
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o maintenance-reminder ./cmd/maintenance-reminder
```

- 全部测试通过；`go vet ./...` 无输出；静态二进制构建成功。
- 覆盖率变化：`internal/httpapi` 63.7% → 64.4%；其余包与上一阶段持平。
- 前端仍仅做静态标记检查（标记存在、重复输入框标记已移除），未引入 Node/浏览器运行时；本机未安装 Node，未执行 JS 引擎语法检查。
- 验证强度边界同 `docs/INVARIANTS.md`：导入合并安全性与负责人优先级为单元/集成测试 + 书面论证，不是形式化证明。

---

## 6. 后续阶段：默认策略定时化与策略编辑界面统一

验证日期：2026-12-17。基线提交：`bda934e`。本阶段修复默认里程碑策略午夜自动推送并统一策略编辑界面；新增迁移 009，未改动其余表结构。

### 改动摘要

1. **默认策略补齐明确时间**：新增迁移 `internal/db/migrations/009_strategy_schedules.sql`。对空 `cron_expr` 的里程碑策略补 `0 9 * * *`，月度策略按月内已有 `monthly_day` 补 `0 9 <day> * *`；周期循环策略保持空表达式沿用间隔触发。内置「默认里程碑提醒」因此默认每天 09:00 而非午夜后首次扫描触发，「月度汇总」默认每月 1 日 09:00。
2. **调度器统一遵守显式计划**：`Scan` 的里程碑单设备路径与周期循环路径新增非空 `cron_expr` 匹配判断；窗口合并路径与月度汇总路径原已匹配。空表达式保留旧版首次扫描兼容语义。
3. **策略编辑界面统一**：`web/static/notifications.js` 中所有策略（默认、新增、编辑）使用同一表单与同一组「什么时候推」选项（每月定时推送、每周定时推送、每天定时推送、自定义 Cron、周期循环提醒），移除无时间的窗口模式；新增策略及无时间旧策略默认落到具体定时计划（每月 1 日 09:00），提示行显示「推送时间：…，下次 …」。提醒档位与汇总范围统一收进「更多选项」。推什么内容仍可选任意模板，保存时按所选模板类型决定渲染布局、按所选计划决定触发时间。
4. **Cron 说明补全**：`cron.Describe` 对任意单时刻的每天/每周/每月计划输出中文说明，不再只识别少数预设。
5. **测试补充**：新增 `TestDefaultStrategiesGetExplicitMorningSchedules`、`TestDefaultMilestoneDoesNotFireAtMidnight`、`TestLegacyEmptyScheduleStillFiresOnFirstScan`、`TestCycleStrategyHonorsExplicitCronSchedule`、`TestPerDeviceMilestoneHonorsExplicitCronSchedule`、`TestDefaultStrategiesExposeAnExplicitSchedule`、`TestCronDescribeReturnsPlainWordsAndNextFire`、`TestStrategyEditorIsUnifiedAndShowsTheSchedule`；更新受迁移 009 影响的旧调度测试夹具（显式清空 `cron_expr` 以模拟旧版无时间策略）。测试函数总数 208 → 216。

### 验证结果

```sh
go test ./... -count=1 -cover
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o maintenance-reminder ./cmd/maintenance-reminder
```

- 全部测试通过；`go vet ./...` 无输出；静态二进制构建成功。
- 覆盖率变化：`internal/httpapi` 64.4% → 64.6%，`internal/scheduler` 80.9% → 81.2%，`internal/cron` 88.7% → 91.2%；`internal/db` 保持 74.3%，其余包持平。
- 服务已重启并监听 `0.0.0.0:20000`。迁移 009 已在现有 `maintenance.db` 生效：登录与策略列表冒烟显示「默认里程碑提醒」`cron_expr='0 9 * * *'` / 「每天 09:00」，「月度汇总」`cron_expr='0 9 1 * *'` / 「每月 1 日 09:00」；`/api/cron-describe` 对 `0 9 1 * *` 返回 `describe='每月 1 日 09:00'`、`next='2027-01-01 09:00'`；内嵌 `notifications.js` 已含统一编辑界面标记且无 `window` 模式标记。原库设备数据保留（现有 8 台设备）。
- 前端仍仅做静态标记检查，本机未安装 Node，未执行 JS 引擎语法检查或真实浏览器交互。
- 验证强度边界同 `docs/INVARIANTS.md`：定时行为由调度扫描单元/集成测试与迁移测试覆盖，未做真实挂钟跨午夜长跑或形式化证明。


---

## 7. 后续阶段：通知策略/模板界面与后端接口完善

验证日期：2026-12-17。基线提交：`6e7f206`。本阶段新增迁移 010，完善策略/模板管理接口、测试推送结果字段与通知页交互；仍保持纯 Go、内嵌静态资源、SQLite 迁移架构，不引入 Node/CGO。

### 改动摘要

1. **迁移 010**（`internal/db/migrations/010_notification_ux.sql`）：`strategies.builtin` 标记 001 种子策略，用户自己创建的策略保持 0；`notification_outbox.strategy_id` 外键（`ON DELETE SET NULL`）按 `strategy_name` 回填，并建立 `idx_outbox_strategy`。调度器所有入队路径写入 `strategy_id`。
2. **策略接口**（`internal/httpapi/data.go`、`server.go`）：策略列表补充 `builtin`、`next_fire`/`next_fires`、`resolved_recipients`、失效账号/令牌提示、`last_push`；新增内置策略 `reset-preview`/`reset` 与策略专属 `notifications`；`/api/notifications` 支持 `strategy_id` 过滤；保存策略校验每月日期仅 1–28 日。
3. **模板接口**（`internal/httpapi/templates.go`）：列表返回引用次数、引用策略、内置默认内容；名称重名不区分大小写拒绝；内置模板可编辑、重置前返回当前/默认差异；新增复制接口；删除前检查引用策略并阻断；`/api/cron-describe` 返回时区、偏移、说明、下次及未来 3 次。
4. **预览与测试推送**（`preview.go`、`testtarget.go`、`import.go`、`pushtokens.go`）：所有预览路径返回 `window_count`；设备/令牌/策略/草稿测试推送统一返回实际渠道、令牌名、实际接收者与策略接收账号。
5. **通知页前端**（`web/static/notifications.js`、`app.js`、`editor.js`、`strategy-editor.js`、`device-test.js`、`token-test.js`、`data.js`、`app.css`、`index.html`）：拆分推送策略/推送模板标签页并保留 DOM 状态；策略卡片、开关即时反馈、重复分钟提示、默认折叠预览、重置确认、策略记录弹窗；四段式策略编辑弹窗、步骤导航、固定底部、未保存确认、服务端未来 3 次/时区、Cron 示例与就地校验、1–28 日提示、模板切换确认与弹窗内编辑模板、真实覆盖数预览与展开/防抖；模板卡片引用/复制/筛选/重置 diff/重名提示/引用删除阻断；全局 Toast、确认弹窗、弹窗焦点锁定/Esc/ARIA 关联、移动端布局。前端所有原生 `alert(`/`confirm(`/`prompt(` 已移除（静态测试守护）。
6. **测试补充**：新增 `internal/httpapi/notification_ux_test.go`（8 个测试：cron 未来 3 次与时区、策略列表字段/重置/记录/删除链接置空、策略重置、模板引用/复制/重置差异/重名/删除阻断、月度 1–28 校验、测试推送实际接收者、预览覆盖数）、`internal/db/migration_010_test.go`、`TestNotificationUXAssets` 静态契约测试，并扩展 `TestDefaultMilestoneDoesNotFireAtMidnight` 断言 outbox `strategy_id`。

### 验证结果

```sh
go test ./... -count=1 -cover
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o maintenance-reminder ./cmd/maintenance-reminder
```

- 全部测试通过；`go vet ./...` 无输出；静态二进制构建成功。
- 覆盖率：`internal/httpapi` 68.0%，`internal/db` 74.3%，`internal/scheduler` 81.2%，`internal/template` 84.6%，其余包与上一阶段持平。
- 验证强度：后端接口、迁移、调度入队字段、测试推送目标字段为机器可检验的集成/单元测试；模板引用与重名、重置目标为集成测试 + 书面论证；前端为静态标记契约检查 + 人工代码审查，并临时使用本机模块缓存中的 Goja 解析器（未写入项目依赖，非 Node/CGO）对 7 个静态 JS 文件做语法解析，全部通过；未执行真实浏览器交互或 DOM/事件运行时测试，差异渲染、焦点锁定、防抖与移动端布局未做自动化验证。上述验证不构成形式化证明。


---

## 8. 策略测试推送直达与记录写入

验证日期：2026-12-17。基线提交：`31bbe7c`。

### 改动摘要

1. **主界面「测试推送」直接发送**（`internal/httpapi/import.go`、`internal/httpapi/preview.go`、`web/static/strategy-editor.js`、`web/static/notifications.js`）：点击策略卡片的「测试推送」不再打开可编辑弹窗，而是 POST `/api/strategies/{id}/test`（`auto_render:true`）。服务端读取策略绑定的实时模板、格式、档位与范围，用 `buildStrategyPreview` 以真实设备渲染「如果触发了这个策略，真实会推送的消息」，发送后在 Toast 中显示实际接收令牌/渠道、接收账号、覆盖设备数和记录写入结果。预览渲染逻辑抽为 `buildStrategyPreview`，编辑器预览与自动测试共用同一实现。
2. **测试推送写入策略记录**（`internal/httpapi/testtarget.go`、`import.go`）：新增 `recordTestPush`，把策略测试推送写入 `notification_outbox` 并关联 `strategy_id`，`trigger_point` 为 `测试推送`（主界面）或 `测试推送（编辑界面）`；成功记录 `status='sent'`、`sent_at`、`msg_id`，失败记录 `status='failed'`、`last_error`。编辑弹窗「测试当前内容」在已有策略上会携带 `strategy_id`，因此也出现在「查看推送记录」；新策略未保存前没有策略记录可关联，仅写系统日志。
3. **测试补充**（`internal/httpapi/notification_ux_test.go`、`static_test.go`）：新增 `TestStrategyCardTestPushRendersRealMessageAndRecords`（自动渲染真实设备数据、写入记录、卡片最近推送更新）、`TestDraftStrategyTestPushRecordsAgainstExistingStrategy`、`TestFailedStrategyTestPushIsRecorded`；静态契约改为断言 `strategyDirectTest`、`auto_render`、`recorded`。

### 验证结果

```sh
go test ./... -count=1
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o maintenance-reminder ./cmd/maintenance-reminder
```

- 全部 Go 测试通过；`go vet ./...` 无输出；静态二进制构建并重启服务。
- 验证强度：自动渲染、策略记录写入、草稿记录关联与失败记录为使用假推送端点的机器可检验集成测试；前端为静态标记契约检查、临时 Goja 语法解析通过（未写入项目依赖）与人工审查；未执行真实浏览器点击或真实 PushPlus 发送测试。上述验证不构成形式化证明。


---

## 9. 独立实例黑盒验证、并发竞态修复与迁移 011

验证日期：2026-12-17。基线提交：`1833fd3`，本轮修复与测试改动在其上完成。

### 黑盒验证方式

- 复制生产库到临时目录 `/tmp/opencode/verify`，在隔离副本中清空令牌与旧 `push.*` 配置、停用令牌，以独立端口 `127.0.0.1:21080` 启动临时实例；生产库与本机真实 PushPlus 均未被用于发送消息。
- 使用 Python 黑盒脚本覆盖 188 项检查：安全头、静态资源、路径穿越、登录/登出/改密、401/CSRF/角色权限矩阵、设置原子校验、用户 CRUD/停用、令牌 CRUD/掩码/引用删除保护、项目/设备 CRUD/级联/重复 SN、策略 CRUD/reset/reorder/preview/cron-describe、模板 CRUD/copy/reset/删除阻断、日志、模板与项目 Excel 导出/上传（含 32MB 限制与非法文件）、备份导出/merge/replace 恢复与安全备份下载、并发操作。
- 首轮 187 项中 182 项通过；修复后发现的问题并更新脚本期望（路径穿越允许 301/404 清理重定向、未知字段返回 `VALIDATION`、通知记录直接返回数组）后，第二轮 188 项全部通过。

### 黑盒发现并修复的真实缺陷

1. **模板名称并发竞态**：原先「先查重、再插入」在并发下可创建同名模板（15 轮 × 12 并发中有 3 轮各出现 2 条同名模板）。修复：
   - 新增迁移 `011_unique_template_names.sql`：在 `push_templates(name COLLATE NOCASE)` 上创建唯一索引 `idx_push_templates_name_nocase`。
   - `internal/db/db.go` 新增 `prepareTemplateNames`：在迁移前（且仅当旧库存在模板表、尚无该索引时）把大小写不敏感的重名模板按 `副本`、`副本 2`… 重命名为未占用名称，已打开 rows 全部关闭后再写入，兼容单连接 SQLite。
   - `internal/httpapi/templates.go`：创建/更新模板命中唯一索引时返回 `400 VALIDATION`「模板名称已存在，请换一个名称」；复制模板命中冲突时重新计算可用名称并重试（最多 20 次），并发复制各自得到独立名称。
2. **重复账号名返回 500**：`createUser` 对 SQLite 唯一约束冲突返回 `400 VALIDATION`「账号名已存在」。
3. **账号名空白/长度校验**：`createUser` 先裁剪首尾空白，再拒绝包含空白或超过 64 字符的账号名，与首次初始化提示规则一致。
4. **更新不存在的账号静默成功**：`updateUser` 在事务内先检查账号存在，未知 id 返回 `404 NOT_FOUND`「账号不存在」。
5. **回归测试补充**：新增 `internal/db/migration_011_test.go`（旧库重名预清理、大小写不敏感唯一索引、重复打开幂等）与 `internal/httpapi/verification_regression_test.go`（用户校验与生命周期、16 并发创建与 4 并发复制模板名称唯一、项目/设备删除级联与 404、通知重试状态、备份安全副本下载与路径校验、模板/项目/设备 Excel 模板下载与导入导出）。

### 自动化验证结果

```sh
go test ./... -count=1 -coverprofile=/tmp/opencode/final-cover.out
go vet ./...
CGO_ENABLED=1 go test -race ./... -count=1
# 8 个 fuzz 目标各 3s
go test <pkg> -run '^$' -fuzz '^<FuzzName>$' -fuzztime 3s
```

- 全部普通测试通过（共 233 个 Test 函数）；`go vet ./...` 无输出；`-race` 全包通过。
- 8 个 fuzz 目标（`FuzzParse`、`FuzzMarkdownSafety`、`FuzzRemaining`、`FuzzParseFlexibleDate`、`FuzzFlexIDUnmarshalJSON`、`FuzzParseBackup`、`FuzzNormalizeHeader`、`FuzzReadXLSX`）各自完成基线语料与 3 秒变异搜索，均 PASS，未生成仓库内 corpus 残留。
- 覆盖率：`internal/httpapi` 75.5%（本轮由 72.2% 提升）、`internal/db` 75.5%、`internal/scheduler` 81.2%、`internal/template` 84.6%、`internal/importexport` 90.1%、`internal/cron` 91.2%、`internal/auth` 83.3%、`internal/config` 74.1%、`internal/push` 63.7%、`cmd/maintenance-reminder` 41.2%；`internal/systemlog` 无测试文件、`web` 仅为内嵌资源。
- 前端：`TestNotificationUXAssets` 等静态契约测试继续守护设置页不再出现旧全局推送默认表单、仅保留令牌管理（`令牌管理`/`新增令牌`/`tokenTable`）、通知双标签页与 Toast/确认框/ARIA 标记；临时 Goja 解析器对全部静态 JS 做过语法解析（未写入项目依赖）。

### 生产库副本迁移与只读检查

- 生产库只读查询前后 SHA-256 一致（`898dc66b...`），数据为 1 用户、8 设备、3 项目、3 条维保金额、3 策略、3 模板、1 令牌、1 出站记录、43 条日志，已应用迁移 010。
- 复制生产库到 `/tmp/opencode/prodcheck` 并清空令牌/禁用令牌后启动实例：迁移 011 成功，记录 11 条迁移，唯一索引 `idx_push_templates_name_nocase` 存在；迁移前后上述各表行数完全一致（1/8/3/3/3/3/1/1/43），模板 id 与名称不变。
- 验证强度：黑盒、并发、迁移、备份与导入导出为机器可检验的隔离实例/集成测试；`-race`、fuzz 与覆盖率是有限搜索和抽样指标；前端为静态契约检查 + 语法解析，未执行真实浏览器 DOM/事件交互；本轮未触发真实 PushPlus 推送，也不构成形式化证明。

---

## 10. 安全、可靠性与工程化全面加固（P0/P1/P2）

验证日期：2026-12-17。基线提交：`9c5306e`。本轮新增迁移 012，仍保持纯 Go、内嵌静态资源、SQLite 迁移架构，不引入 Node/CGO 运行时依赖。

### 改动摘要

1. **凭据与数据库安全**：推送令牌使用 AES-256-GCM 加密存储（`internal/secrets`，密钥来自 `MAINTENANCE_SECRET_KEY` 或 0600 `maintenance.key`），旧明文令牌启动时事务迁移；`data.go` 创建/更新用户令牌同样加密。数据库 `Open` 收紧权限为 0600，拒绝高于程序支持版本的 schema，迁移前用 `VACUUM INTO` 生成 0600 快照并保留最近 5 份。新增单实例 `flock` 锁（`internal/instance`），第二实例立即退出并给出明确错误。
2. **迁移 012**：`012_unique_project_names.sql` 建立 `lower(trim(name))` 唯一索引；旧库重复项目名在迁移前重命名为「副本」/「副本 N」保留设备归属，不自动合并。
3. **HTTP 安全与运维接口**：安全响应头（CSP、X-Frame-Options、nosniff、Referrer-Policy、按 HTTPS 下发 HSTS）、请求 ID、panic 恢复、访问日志、>/2MB JSON 限制（413 `PAYLOAD_TOO_LARGE`）、可信代理驱动的真实 IP/HTTPS 判断、按 IP+用户名滑动窗口登录限流；新增 `/api/health` 就绪检查和管理员 `/api/system/status`（迁移版本、扫描/成功时间、outbox 队列、备份数量与年龄、磁盘空间），设置页增加「运行状态」面板。
4. **会话与权限**：修改密码、管理员重置密码或停用账号时撤销该用户全部 session；改密后事务签发新 session 与新 CSRF，前端同步 `state.csrf`；未知用户更新返回 404，账号名裁剪/空白/长度与唯一冲突返回 400。
5. **备份增强**：导出/恢复加入整文件 SHA-256 校验（旧无校验和备份兼容）；可选密码导出 Argon2id + AES-256-GCM 加密 `.mrbak`；`/api/backup/export`、`/api/backup/inspect` 支持加密备份预览与错误密码/篡改拒绝；安全备份采用 0600 权限与唯一随机后缀并清理旧份；前端支持 `.json`/`.mrbak`、密码弹窗、拖放导入与移动端按钮布局。
6. **调度可靠性**：扫描与投递拆分双 goroutine，投递每 15 秒拉取 outbox；`scanWithCatchUp` 在 `reminder_catch_up_window` 内补发错过的 cron 分钟；重试退避 ±20% jitter；`push.HTTPError`/`push.APIError` 区分永久错误并标记「永久错误：」，永久失败不自动重试；`Cleanup` 清理过期 session 及按 `retention_days` 清理 attempts/logs/已发送 outbox。
7. **CLI、工程与文档**：`main` 增加 `-version`、`-check-config`、JSON slog、TLS `ServeTLS`、HTTP 超时与 `MaxHeaderBytes`、实例锁、凭据密钥配置和调度器优雅停止；CI 工作流（gofmt、vet、普通测试、`-race`、静态构建与配置检查、govulncheck 提示项）、标签发布工作流与 `make release` 生成四平台二进制和 `SHA256SUMS`；新增 `config.example.yaml`、`docs/RESTORE_DRILL.md`；`.gitignore` 排除 `config.yaml`、`backups/`、主密钥和证书，取消 `config.yaml` 的 Git 跟踪。
8. **测试补充**：新增备份校验/加密/安全副本测试、调度补发/永久与临时错误/jitter/Cleanup 测试、会话撤销/安全头/CSP/JSON 限制/静态资源无内联事件测试、健康与系统状态测试、配置安全字段解析/校验与 Save 往返测试、令牌加解密与旧明文迁移测试、数据库启动安全与单实例锁测试、迁移 012 与限流测试。

### 自动化验证结果

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
CGO_ENABLED=1 go test -race ./... -count=1
make release VERSION=vtest && (cd dist && sha256sum -c SHA256SUMS)
./dist/maintenance-reminder-linux-amd64 -config config.example.yaml -check-config
```

- `gofmt -l .` 无输出；`go build ./...`、`go vet ./...` 通过；全部普通测试通过；`-race` 全包通过；`make release` 生成的 4 个平台二进制校验和全部 OK，`-version` 输出 `vtest`，`-check-config` 通过。
- 前端 8 个静态 JS 文件用临时 Goja `parser.ParseFile` 做语法解析全部 OK（未写入项目依赖）；`TestStaticAssetsAvoidInlineHandlersAndCarryNewPanels` 守护全部静态资源无内联 `on*=`/`javascript:` 且包含运行状态与加密备份标记。

### 隔离黑盒与生产副本迁移验证

- 以新二进制复制生产库到 `/tmp/opencode/verify2`，清空令牌值并禁用令牌、清空 `push.*` 配置、使用独立端口 21080 和 `reminder_catch_up_window: 0s` 启动；未触碰生产库，也未触发真实 PushPlus 推送。
- 迁移前 `schema_migrations` 最高为 011，启动后应用 `012_unique_project_names.sql`；迁移前后各表行数一致（用户 1、项目 3、设备 8、策略 3、模板 3、令牌 1、出站记录 1、日志 51），`idx_projects_name_nocase` 存在且无规范化重名。数据库、配置、锁文件与生成的 `maintenance.key` 权限均为 0600。
- 在该隔离实例上运行原有黑盒脚本：**188 项全部 PASS，0 FAIL**（涵盖安全头、认证/CSRF/角色、设置校验、策略/模板、设备与导入导出、备份导出/merge/replace/安全副本路径校验、15×12 模板并发等）。
- 另建 `/tmp/opencode/verify3` 副本（停用全部策略与令牌、保留生产明文令牌值但清空 `push.*`）：启动后令牌列变为 `enc:v1:`（长度 87，不再包含明文）；同一配置启动第二实例退出码 1 并报告「另一个程序实例正在运行」；重启后使用同一密钥登录与令牌列表正常，掩码显示 `be34********cd77`，无待发送 outbox。
- 验证强度：上述为隔离副本/集成与黑盒测试，仍非形式化证明；未做真实浏览器 DOM/事件交互，也未触发真实推送。

### 依赖漏洞扫描结果与已知事项

`govulncheck v1.1.4 ./...` 当前报告 58 条影响路径：44 条来自 Go 1.24.6 标准库（修复版本为 Go 1.26.x），以及 `github.com/xuri/excelize/v2@v2.9.1`（14 条）和 `golang.org/x/net@v0.42.0`（9 条，部分与标准库条目重叠）。这些依赖的已修复版本（excelize v2.11.1、x/net v0.60+/v0.64）均要求 Go 1.26，而当前运行环境仅提供 Go 1.24.6，因此本轮保持 `go 1.24.0` 兼容构建，将 CI 的 govulncheck 配置为提示项并在 `.github/workflows/ci.yml` 注明升级路线；后续将 Go 工具链升级到 1.26 后应同步升级依赖并移除 `continue-on-error`。

---

## 11. 老板化看板、续保跟进、可观测性与 Go 1.26 升级

验证日期：2026-12-18。基线提交：`ae46ce9`。新增迁移 013，仍保持纯 Go、内嵌静态资源、SQLite 架构；Node 仅用于 CI 的 Playwright 回归，不进入生产运行时。

### 改动摘要

1. **看板与老板视角**：登录默认打开「今天要关注的事」，顶部红黄绿灯状态面板（提醒服务/消息推送/数据备份，带修复入口）；四类互斥统计卡（已过期、30 天内、31–90 天、90 天后）+ 规则说明；「优先处理清单」按紧迫度排序，含复制催办话术和记录跟进；本月续保清单弹窗/Excel 导出/打印；高级筛选默认收起；环形图与 12 个月柱状图带结论并支持下钻；移动端设备表卡片化、打印样式与 `:root` CSS 设计变量。
2. **续保跟进与只读脱敏**：迁移 `013_renewal_followups.sql` 新增 `renewal_followups`；`PUT/POST /api/devices/{id}/followup`，校验状态/金额/日期，写 `followup_updated` 审计；设备创建/更新可携带跟进；`/api/dashboard` 与 `/api/devices` 返回跟进；`privacy.go` 对只读账号脱敏项目/设备/看板/月度清单中的手机号、邮箱、备注、跟进金额与备注。
3. **接口与统计口径**：统一业务时区 `businessLocation/businessNow/daysBetween/monthRange`；`/api/dashboard` 一次返回 `summary`、`attention`、`monthly`（连续 12 个月补零）、`vendors`、旧统计字段兼容值与管理员 `system`；`/api/devices` 默认仍返回数组，带 `paged=1`/分页参数时返回 `{items,total,limit,offset,page,page_size,has_more,summary}` 并支持排序与新旧 bucket；新增 `GET /api/renewals/monthly` 与 `GET /api/renewals/monthly.xlsx`（导出写 `renewal_list_exported` 审计）。
4. **可观测性与恢复安全**：`/api/health` 与 `/api/system/status` 增加三盏灯、`overall`、`alerts`、连续失败、永久失败、卡死 `sending` 租约、备份逾期（7 天黄/30 天红）与修复入口，未备份时明确提示「还没有下载过备份」；投递开始回收过期租约；慢请求阈值 `MAINTENANCE_SLOW_REQUEST_MS`（默认 800ms）记录 `slow_request`；日志敏感键值（password/token/authorization/cookie/confirm 等）替换为 `***`；覆盖恢复必须提交确认词 `清空并恢复`（缺失/错误 400 `BACKUP_CONFIRM`），合并恢复不需要；备份导出/检查/恢复/安全副本下载均写审计；`/api/backup/info` 增加 `latest`、`restore_confirm`、`key_separation`。
5. **前端拆分与工程门禁**：`app.js` 拆为 `core.js`/`dashboard.js`/`devices.js`/`settings.js`/精简 `app.js`，更新 `index.html` 加载顺序与 `data.js` 恢复确认词/密钥提示/`renewal_followups` 标签；`static_test.go` 与 `security_hardening_test.go` 改为聚合检查拆分脚本并增加新 UI 标记；Go 1.26.12 + excelize v2.11.1 + x/net v0.64.0 等依赖升级；CI 升级到 Go 1.26.x，`govulncheck` 从提示项改为阻断项，新增仅 CI 运行的 Playwright 浏览器回归作业；发布工作流同步 Go 1.26.x。
6. **测试补充**：新增 `owner_ux_test.go`（看板互斥统计/关注清单/补月/跟进 CRUD 与审计/分页排序/只读脱敏/月度清单与 Excel/状态灯/备份逾期/卡死租约/恢复确认词/安全副本下载审计/日志脱敏）；`tests/browser/` 新增 Playwright 配置、隔离数据库 seed 与 7 个浏览器用例；`newTestServerWithDB` 使用临时数据库路径隔离备份目录，避免测试间共享安全副本。

### 自动化验证结果（Go 1.26.12）

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
CGO_ENABLED=1 go test -race ./... -count=1
govulncheck ./...            # golang.org/x/vuln/cmd/govulncheck@v1.11.0
make release VERSION=vtest-r2 && (cd dist && sha256sum -c SHA256SUMS)
./dist/maintenance-reminder-linux-amd64 -config config.example.yaml -check-config
```

- `gofmt -l .` 无输出；`go build ./...`、`go vet ./...` 通过；全部普通测试通过；`-race` 全包通过（`internal/httpapi` 约 146s；最终健康提示修正后对看板/状态灯/过滤测试再次 `-race` 通过）。
- `govulncheck v1.11.0 ./...` 输出 **No vulnerabilities found**（此前 Go 1.24 下的 58 条影响路径已随 Go 1.26 与依赖升级清零）。
- 前端 12 个静态 JS 文件（`app.js`、`core.js`、`dashboard.js`、`data.js`、`devices.js`、`settings.js`、`editor.js`、`notifications.js`、`strategy-editor.js`、`device-test.js`、`token-test.js`、`logs.js`）用临时 Goja 解析器全部 OK；静态契约测试通过。
- `make release` 生成的 4 个平台二进制校验和全部 OK；`-version` 输出 `vtest-r2`；`-check-config` 通过。

### 隔离黑盒与生产库副本迁移验证

- 复制生产库（迁移 012，只读备份）到 `/tmp/opencode/verify5`，将 `push_tokens.token_value` 清空、`enabled=0`、`users.pushplus_token=''` 并删除 `push.*` 设置，配置 `reminder_scan_interval: 24h`、`reminder_catch_up_window: 0s`、无 `pushplus_token`，在 `127.0.0.1:21080` 启动新二进制；生产库与生产进程未被修改。
- 启动自动应用 `013_renewal_followups.sql`；隔离副本上运行更新后的黑盒脚本：**198 项全部 PASS，0 FAIL**（原 188 项 + 看板 summary/补月、状态灯、恢复确认词缺失/错误校验、备份信息密钥分离提示等）。
- 恢复确认词：`replace` 缺少或错误确认词返回 400 `BACKUP_CONFIRM`，提交 `清空并恢复` 后成功并生成 0600 安全副本；merge 恢复不需要确认词；备份导出/检查/恢复/安全副本下载与月度清单导出的审计由测试和黑盒脚本覆盖。
- 透明说明：首次隔离准备脚本误用列名 `token`（实际为 `token_value`），导致 `/tmp/opencode/verify4` 副本短暂以复制来的加密令牌启动；启动扫描未产生任何新的 outbox 记录或投递尝试（副本中 2 条 `sent` 为生产历史），随即停止该实例、清空令牌字段，并在 `/tmp/opencode/verify5` 重新完成上述全部验证。**未向真实 PushPlus 发送消息。**

### 已知事项与验证边界

- 本地环境无 Node/npm 且网络受限，Playwright 用例已编写并接入 CI，但**本地未执行真实浏览器运行**；CI 作业使用隔离临时数据库、空令牌与关闭补发窗口，不会触发真实推送。浏览器回归的真实执行结果以首次 CI 运行为准。
- 本轮提交 `ca44742` 已于 2026-12-18 通过用户提供的个人访问令牌与代理 `192.168.249.1:7897` 推送到 `origin/main`（`9c5306e..ca44742`）；令牌仅通过临时环境变量/命令内凭证助手使用，未写入 remote、Git 配置或仓库文件。`govulncheck` 在 CI 使用 `@latest`，本地验证使用 v1.11.0。
- 生产部署：重启前已备份数据库/配置/主密钥至 `/tmp/opencode/prod-pre-r2/`；新进程 PID `236238`，启动时自动应用 `013_renewal_followups.sql` 并生成迁移前快照 `maintenance.db.pre-migrate-20261218-105000.bak`；`/api/health` 为绿色，`/api/dashboard` 返回 8 台设备/4 条关注/12 个月/3 盏灯，分页设备接口与拆分静态资源均正常，令牌解密正常，outbox 仍为 2 条历史 `sent`、无待发送记录，未触发真实推送。
- 本机 `go 1.26.12` 通过 `GOTOOLCHAIN=go1.26.12` 运行，`YAML` 配置与黑盒脚本均基于临时目录与临时数据库；上述验证为集成、静态契约与隔离黑盒级别，不构成形式化证明。
