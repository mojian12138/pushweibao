# 不变量清单与验证边界

本文列出系统当前依赖的隐式不变量、代码中的落点以及守护它们的测试。这里的"验证"只包含三类：

- **机器可检验**：普通单元/集成测试对明确输入的断言。
- **属性/模糊测试**：有限次数的随机或变异输入搜索，没有发现反例不等于证明。
- **书面论证**：根据实现结构说明为什么成立，供审查和后续改动用。

项目没有接入 Lean、TLA+ 等证明助手，因此**不声称完成了形式化证明**。所有"不变量"均为规格说明 + 测试/fuzz 反例搜索 + 书面论证的组合，验证强度逐条标注。

## 1. 金额与维保次数

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| M1 | 金额以分为单位的整数存入 `device_maintenance_costs.amount_cents`，不接受负数和超过两位小数的输入 | `centsOfAmount`、`validateMaintenanceCosts`、`insertMaintenanceCosts`（`internal/httpapi/data.go`） | 机器可检验：`TestCentsOfAmountProperty`、`TestDeviceMaintenanceCostsAndStandaloneProject`、`TestMaintenanceTotalIsExactSum`；数据库 `CHECK(amount_cents >= 0)` 兜底 |
| M2 | `MaintenanceTotal` 由每条记录的整数分求和后再换成元，不直接累加浮点元数 | `maintenanceTotal` | 属性测试：`TestMaintenanceTotalIsExactSum` 随机 0..100 条记录，要求总分完全一致；书面论证：先 `centsOfAmount` 取整再累加 `int64` |
| M3 | 保存设备时，维保次数的 `seq` 从 1 连续编号，备注去除首尾空白；最多 100 条 | `validateMaintenanceCosts`、`maxMaintenanceCosts` | 机器可检验：`TestMaintenanceTotalIsExactSum`（含超限与三位小数拒绝）、`TestDeviceMaintenanceCostsAndStandaloneProject` |
| M4 | 导入金额列支持 `第N次维保金额/费用`，按序号排序；同序号列的顺序必须确定，不能依赖 map 遍历顺序 | `parseImportCosts`（`internal/httpapi/import.go`） | 机器可检验：`TestParseImportCostsAndAmountProperty`（重复调用 100 次比较顺序）；实现按 `(seq, name)` 排序 |
| M5 | 导入金额拒绝 `NaN`、`Inf`、负数和非数字；空值视为未填写 | `parseImportAmount` | 机器可检验：`TestParseImportCostsAndAmountProperty`；书面论证：`strconv.ParseFloat` 后显式 `math.IsNaN/IsInf` 检查 |

## 2. 日期与状态

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| D1 | 维保开始/结束日期只接受 `YYYY-MM-DD`、`YYYY/M/D`、`YYYY-M-D`、`YYYY/MM/DD`，解析结果不带时分秒，保存前规范为 `YYYY-MM-DD` | `parseFlexibleDate`、`validateDevice`（`internal/httpapi/data.go`） | 机器可检验：`TestParseFlexibleDateProperty`、`TestValidateDeviceProperty`（拒绝 2 月 30 日、13 月、时间戳等）；模糊测试：`FuzzParseFlexibleDate`（要求午夜、规范形可往返） |
| D2 | 结束日期不得早于开始日期 | `validateDevice` | 机器可检验：`TestValidateDeviceProperty` |
| D3 | 设备状态只允许 `active`/`renewed`/`retired`，空值默认为 `active` | `validateDevice`、`defaultStatus`；数据库 `CHECK` 约束 | 机器可检验：`TestValidateDeviceProperty`、迁移 006 的 `CHECK(status IN (...))` |
| D4 | 设备必填字段为去除首尾空白后的厂商、型号、SN；备注与负责人/合同号/项目名也去除首尾空白 | `validateDevice` | 属性测试：`TestValidateDeviceProperty` |
| D5 | JSON 中的 `project_id` 必须是 64 位整数或整数字符串；小数、指数形式、溢出和非数字一律拒绝，空串/null 视为 0 | `FlexID.UnmarshalJSON`（`internal/httpapi/data.go`） | 机器可检验：`TestFlexIDUnmarshalJSONProperty`；模糊测试：`FuzzFlexIDUnmarshalJSON`（可解码值编码后可往返） |

## 3. 序列号与项目归属

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| P1 | `devices.project_id` 可空，删除项目时设备保留并将 `project_id` 置空（`ON DELETE SET NULL`） | `internal/db/migrations/006_device_costs_optional_project.sql` | 机器可检验：`TestDeletingAProjectKeepsItsDevices`、`TestMigration006KeepsDevicesAndReferences` |
| P2 | 项目内 SN 唯一；单采设备（`project_id IS NULL`）之间 SN 唯一；不同项目可使用相同 SN | 迁移 006 的 `UNIQUE(project_id, serial_number)` 与部分唯一索引 `idx_devices_standalone_serial` | 机器可检验：`TestDeviceMaintenanceCostsAndStandaloneProject`、`TestMigration006KeepsDevicesAndReferences`（重复单采 SN 被拒）；测试未穷举所有项目组合，由 SQLite 约束保证 |
| P3 | 设备表单通过 `project_name` 解析项目：空名且无项目资料 => 单采（`project_id=0`）；空名但带项目资料 => 拒绝；已有名称 => 复用并更新完整项目资料；新名称 => 创建项目 | `resolveDeviceProject`、`createDevice`/`updateDevice`（`internal/httpapi/data.go`） | 机器可检验：`TestDeviceMaintenanceCostsAndStandaloneProject`、`TestProjectDetailsTravelWithDevicesAndCanBeEdited`、`TestGetDeviceReturnsProject` |
| P4 | 负责人/合同号统一以项目的 `owner`/`contract_no` 为准：设备表单和导入模板不再提供重复的设备列；列表显示、提醒/预览/测试推送在设备关联项目时优先使用项目负责人，旧 `devices.owner/contract_no` 仅作兼容兜底，保存设备未显式传值时保留旧列不覆盖；设备接口返回 `project_info` 时包含项目全部字段 | `devices`/`projects` 读写 SQL、`web/static/app.js`、`preview.go`、`scheduler.go`、`import.go` | 机器可检验：`TestProjectDetailsTravelWithDevicesAndCanBeEdited`、`TestProjectOwnerTakesPrecedenceOverLegacyDeviceOwner`、`TestDevicesUsesProjectOwnerBeforeLegacyDeviceOwner`、`TestStaticAssetsServeTheCurrentBuild`（不再含 `name="owner"`/`name="contract_no"` 且守卫列表 fallback 标记）；书面论证：SQL `COALESCE(NULLIF(p.owner,''),NULLIF(d.owner,''),'')` |
| P5 | 删除设备时级联删除其维保金额行；`notification_outbox` 对设备的引用在删除后置空而非删除消息 | 迁移 006 外键 | 机器可检验：`TestMigration006KeepsDevicesAndReferences` |
| P6 | 导入时项目信息列只在 `项目` 非空时生效；空 `项目` 的设备不带项目；旧模板设备行负责人/合同号仅在项目行对应项目列为空时作为项目资料兜底，单采行仍可保留旧设备列 | `importDevices`（`internal/httpapi/import.go`） | 机器可检验：`TestDeviceImportCostsAndStandalone` |
| P7 | 导入更新已有项目时只补充空字段，不覆盖任何已有非空值；同一次导入中同名项目只创建一行，首行非空值优先，后续行只补空字段，空字段不覆盖已填值；仅填项目名称不会清空或改动项目资料 | `importProjectCache`、`mergeProjectInfo`、`flush`（`internal/httpapi/import.go`） | 机器可检验：`TestImportMergesRepeatedProjectRows`、`TestImportExistingProjectOnlyFillsBlankFieldsAndWarns`；书面论证：`mergeProjectInfo` 的 `mergeField` 仅在目标为空时赋值，非空且不同只记录冲突 |
| P8 | 项目按名称查找有索引 `idx_projects_name`，出站消息尝试记录按 `outbox_id` 有索引 `idx_attempts_outbox` | `internal/db/migrations/008_indexes.sql` | 机器可检验：`TestLookupIndexesExist` |
| P9 | 导入时被保留的已有非空字段冲突逐行写入 `warnings`（行号 + 字段 + 原值 + 导入值），导入仍成功并提交设备；前端导入完成弹窗展示 `warnings` | `importDevices`、`importexport.Result`、`web/static/app.js` | 机器可检验：`TestImportExistingProjectOnlyFillsBlankFieldsAndWarns`、`TestImportMergesRepeatedProjectRows`、`TestStaticAssetsServeTheCurrentBuild`（守卫 `x.data.warnings`） |

## 4. 导入模板与表头

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| I1 | 模板表头中必需列带 `★` 装饰；`normalizeHeader` 去掉首尾空白与首尾的 `★☆*`，且幂等；列名内部的 `*` 保留 | `internal/importexport/xlsx.go` | 属性测试：`TestNormalizeHeaderProperty`、`TestReadXLSXHeaderDetectionAndTrimming`；模糊测试：`FuzzNormalizeHeader`（只搜索无反例，且第一次运行的过强断言已被修正为"首尾无标记 + 幂等"） |
| I2 | 读取 XLSX 能在标题/说明等前置行之后找到表头行；模板默认带一条可导入的设备预设行和日期格式 | `ReadXLSX`、`WriteDeviceTemplate` | 机器可检验：`TestDeviceTemplateHasGuideSheetsAndStarredHeaders`、`TestDeviceTemplateComesWithPresetRow`、`TestReadXLSXLocatesPrefilledHeader` |
| I3 | 厂商下拉预设由后端 `importexport.VendorOptions` 提供，首项为 `H3C`；Excel 列表验证不阻止手动输入；导入模板不再包含重复的设备负责人/合同号列 | `VendorOptions`、`device_template.go`、`deviceOptions` | 机器可检验：`TestDeviceOptionsStartWithH3C`、`TestDeviceTemplateVendorDropdownAllowsTypedValues`、`TestDeviceTemplateHasNoDuplicateDeviceOwnerOrContractColumns` |
| I4 | 任意字节流都必须被 `ReadXLSX` 安全拒绝或解析，不能 panic | `ReadXLSX` | 模糊测试：`FuzzReadXLSX`；书面论证：使用 excelize 读取并返回错误 |
| I5 | 上传超过 32 MB 返回 413，非 Excel 文件返回 400 | `uploadedFile`、`failUpload` | 机器可检验：`TestImportRejectsBodyAboveConfiguredLimit` |

## 5. 模板占位符与渲染

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| T1 | 任意已知占位符（`AllMarkers()`）都是 `KnownAnywhere`；`Validate` 恰好拒绝含未知占位符的模板；空模板合法（调用方回退默认值） | `internal/template/template.go` | 属性测试：`TestEveryKnownMarkerValidatesAndRenders`、`TestValidateMatchesKnownAnywhere`；机器可检验：`TestValidateAcceptsKnownMarkers`、`TestValidateAllowsAnEmptyTemplate`、`TestValidateRejectsUnknownMarkers`、`TestUnknownListsEachMarkerOnce` |
| T2 | `RenderAny` 对当前设备/汇总数据填完所有已知占位符，不残留 `{{...}}`；未知占位符在渲染结果中保留可见 | `RenderAny`、`RenderContent` 等 | 机器可检验：`TestEveryKnownMarkerValidatesAndRenders`、`TestRenderAnyLeavesNoKnownMarkerBehind`、`TestRenderAnyFillsEveryKindOfMarker`、`TestRenderKeepsUnknownMarkersVisible` |
| T3 | 策略绑定的模板可以来自其他类型；渲染路径按模板内容（`AsksForSummary`/`AsksForList`）选择汇总/列表/单设备，不按策略类型猜 | `AsksForSummary`、`AsksForList`、调度器与预览 | 机器可检验：`TestAsksForSummaryAndListEncoding`、`TestPreviewFillsEveryKindOfTemplate`、`TestPreviewFillsASummaryTemplateOnAMilestoneStrategy`、`TestStrategyListShowsAFilledSummary`、`TestCycleTriggerWithASummaryTemplateIsFilled`、`TestSummaryTemplateOnAMilestoneTriggerIsFilled` |
| T4 | 所有内置预设（html/txt/markdown × milestone/monthly/cycle）标题、正文、明细项均可通过校验且渲染后无占位符残留 | `DefaultBodyFor` 等 | 机器可检验：`TestDefaultPresetsValidateAndRender`、`TestPresetsAreValidTemplates`、`TestPresetBodyHasNoMarkerLeft` |
| T5 | 标题模板与明细项模板只接受各自的已知占位符并完整渲染；预览接口校验 `item` 模板 | `ValidateTitle`、`ValidateItem`、`preview.go` | 机器可检验：`TestTitleAndItemMarkersRenderCompletely`、`TestPreviewValidatesItemTemplate`、`TestTestPushRejectsMarkers` 系列 |
| T6 | Markdown 渲染对文本做 HTML 转义，对代码块保留原文并转义；HTML 预览会去掉 `script/style/iframe/object/embed/link/meta` 成对及单个标签 | `RenderMarkdown`、`RenderAsHTML`、`stripDangerousTags`（`internal/template/markdown.go`） | 机器可检验：`TestRenderMarkdownEscapesTheText`、`TestRenderMarkdownKeepsTheCodeAsItIs`、`TestStripDangerousTagsRegression`、`TestRenderAsHTMLRemovesTheDangerousTags`；模糊测试：`FuzzMarkdownSafety`（对四种输出检查上述七类危险标签不残留） |
| T7 | 策略编辑绑定模板后，列表查询与测试推送读取模板当前内容，不使用策略保存时的旧快照 | `listStrategies` 的 JOIN、测试推送查询、`Scan` 的 JOIN | 机器可检验：`TestStrategyListWithBoundTemplateDoesNotDeadlock`、`TestStrategyTestPushUsesTheEditedTemplate`、`TestStrategySendsTheEditedTemplate`、`TestStrategyListShowsTheRenderedMessage` |

## 6. Cron 表达式

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| C1 | 接受 5 字段表达式（分 时 日 月 周）、`*`、单值、列表、范围、步长、英文月/周名、`@yearly/@annually/@monthly/@weekly/@daily/@midnight/@hourly`、`@every 1..24h` 整小时；拒绝 6 字段及非法范围 | `internal/cron/cron.go` | 机器可检验：`TestParseAcceptsTheCommonForms`、`TestParseRefusesTheBrokenForms`、`TestParseSingleValueWithStep`、`TestEveryMacroRange`；模糊测试：`FuzzParse` |
| C2 | `@every 24h` 等价于每天 00:00，而不是 `*/24` 造成的每天生效；`@every >24h` 明确报错，不静默变成每天 | `Parse` | 机器可检验：`TestEveryMacroRange`（1..24 小时全部有效，25/48/0/90m 等拒绝） |
| C3 | `Next(from)` 严格晚于 `from`，保留 `from` 的时区，返回时间必须 `Matches`；`Matches(t)` 为真时，`Next(t-1 分钟)` 必须等于 `t`（分钟粒度无更早匹配） | `Matches`、`Next` | 属性测试：`TestNextMatchesAndIsImmediateProperty`；对优化跳过逻辑与逐分钟扫描的比较：`TestNextAgreesWithMinuteByMinuteScan` |
| C4 | 搜索上限按公历 400 年周期覆盖所有合法日程（含 2096 后 2104 的闰日）；永不匹配的日期（如 2 月 31 日）返回零值且不挂起 | `Next` | 机器可检验：`TestNextMatchesAndIsImmediateProperty`（2096→2104 闰日、2 月 31 日零值）、`TestEveryMacroRange`；书面论证：400 年周期覆盖闰年规则 |
| C5 | 当"日"和"周"都受限时按 vixie cron 的 OR 语义，只有一天受限时按该字段 | `Matches`、`dayMatch` | 机器可检验：`TestMatches`、`TestNextAgreesWithMinuteByMinuteScan`；`FuzzParse` 对任意可解析表达式检查 `Next` 与 `Matches` 的一致性 |
| C6 | 调度器周期执行不超过 1 分钟，并在挂钟分钟边界对齐，避免错过 `16:58` 等 cron 分钟 | `scanDelay`、`Scheduler.Run` | 机器可检验：`TestScanDelayAlignsToMinuteBoundary` |
| C7 | `Describe` 对每日、每周、每月单时刻计划都返回中文说明（如「每天 08:00」「每周二 07:30」「每月 15 日 06:45」），复杂表达式原样返回；`/api/cron-describe` 同时返回分钟粒度的下一次触发时间 | `cron.Describe`、`cronDescribe` | 机器可检验：`TestDescribeNamesTheSchedule`、`TestCronDescribeReturnsPlainWordsAndNextFire` |

## 7. 调度、去重与提醒

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| S1 | 扫描入队使用唯一 `dedupe_key` 且 `ON CONFLICT(dedupe_key) DO NOTHING`：同一事件重复扫描或并发扫描不重复提醒，先写入的内容保留 | `outboxInsertSQL`、`Scan` | 机器可检验：`TestEnqueueDeduplicatesByKey`、`TestMilestoneWindowDoesNotRepeatOnTheSameDay`、`TestScanCatchesUpMilestonesOnceAndHonorsDeviceOverride` |
| S2 | 一次扫描的全部出站消息与 `scheduler.last_scan_date` 在同一事务提交；渲染或查询失败时整批回滚（不再留下部分入队） | `Scan`（`internal/scheduler/scheduler.go`） | 机器可检验：全部扫描/调度测试在事务路径下通过；书面论证：先解析收件人与令牌（需要读库），再开启事务并只执行预编译 INSERT，最后提交 |
| S3 | 同一扫描中单采设备不写 `device_id`（NULL），设备策略覆盖 `strategy_override` 只影响对应策略 | `Scan`、`applicableDevices`、`nullID` | 机器可检验：`TestScanQueuesMilestoneForStandaloneDevice`、`TestScanCatchesUpMilestonesOnceAndHonorsDeviceOverride`、`TestEnqueueDeduplicatesByKey` |
| S4 | `remaining(end, today)` 返回公历日差：到期日减今天，正数表示未来、负数表示已过期，任意合法日期对满足反对称性 | `remaining`（`internal/scheduler/scheduler.go`） | 属性测试：`TestRemainingDaysProperty`（闰年边界）；模糊测试：`FuzzRemaining`（`remaining(a,b) == -remaining(b,a)`） |
| S5 | 收件人令牌选择顺序：账号绑定令牌 > 策略令牌 > 全局令牌；群组令牌使用 topic，同一收件人去重 | `targets`、`recipients` | 机器可检验：`TestTargetsPrefersAccountToken`、`TestTargetsFallsBackToStrategyToken`、`TestTargetsUseTopicForGroupTokens`、`TestTargetsDeduplicateGroupRecipients` |
| S6 | 每条出站消息保留入队时的格式；投递按格式发送，超时/重试上限与推送加通道校验生效，推送错误码写入尝试记录 | `Deliver`、`deliverOne`、`push` | 机器可检验：`TestDeliverUsesTheFormatOfTheQueuedMessage`、`TestEnqueueKeepsTheFormatOfTheStrategy`、`TestDeliverStopsAtTheRetryLimit`、`TestDeliverRecordsThePushPlusCode`、`TestDeliverUsesConfiguredGlobalToken` |
| S7 | 策略带非空 `cron_expr` 时，里程碑（窗口合并与单设备两条路径）、月度汇总和周期循环四条分支都只在 cron 匹配的分钟触发；空表达式保留旧版首次扫描兼容语义。内置默认策略由迁移 009 获得明确上午计划，默认里程碑不会在 00:00 触发 | `Scan` 各分支、`009_strategy_schedules.sql` | 机器可检验：`TestDefaultMilestoneDoesNotFireAtMidnight`、`TestLegacyEmptyScheduleStillFiresOnFirstScan`、`TestCycleStrategyHonorsExplicitCronSchedule`、`TestPerDeviceMilestoneHonorsExplicitCronSchedule`、`TestDefaultStrategiesGetExplicitMorningSchedules`；未覆盖真实挂钟跨日运行 |

## 8. 认证、CSRF、权限与设置

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| A1 | 会话 cookie 仅保存随机令牌，数据库只存其哈希（`auth.TokenHash`）；会话过期、用户停用或缺失时返回 401；cookie 带 HttpOnly 与 SameSite=Strict | `Server.session`、`login`、`auth` | 书面论证 + 机器可检验：`TestPasswordAndTokens`、`TestBackupRestoreKeepsTheCurrentAccount`；未对浏览器 cookie 安全属性做端到端测试 |
| A2 | 所有非 GET/HEAD 请求（`/api/password` 除外）必须带与会话匹配的 `X-CSRF-Token`，否则 403；强制改密用户在改密前不能调用其他写接口 | `requireUser`（`internal/httpapi/server.go`） | 书面论证；集成测试通过 `login` 获取 csrf 并用于写请求，未覆盖每条路由的缺 token 反例 |
| A3 | 除公开登录/静态资源外，所有 `/api/*` 需要登录；管理接口需要 `role == "admin"`，普通用户返回 403 | `Server` 路由表、`requireAdmin` | 机器可检验：`TestBackupRequiresAdmin`；其余路由由同一包装器保护（书面论证） |
| A4 | 设置保存是原子的：任一字段无效时整次保存不写入任何字段；合法的 push 设置持久化并可读回 | `putSettings` | 机器可检验：`TestRejectedSettingsLeaveNothingSaved`、`TestSettingsExposePushDefaults`、`TestGlobalPushTokenSettingsAreMaskedAndUsed` |
| A5 | 策略列表按排序值返回并拒绝非法重排列表；项目/设备变更写入系统日志 | `listStrategies`/`reorderStrategies`、`auditMutation` | 机器可检验：`TestStrategyReorderRejectsInvalidListsAndPersistsOrder`、`TestProjectMutationAppearsInSystemLog` |
| A6 | 创建账号先裁剪首尾空白并拒绝含空白或超过 64 字符的账号名；重复账号名返回 `400 VALIDATION` 而非 500；更新不存在的账号返回 `404 NOT_FOUND`；新账号默认 `must_change_password=1`，停用账号无法登录 | `createUser`/`updateUser`（`internal/httpapi/data.go`） | 机器可检验：`TestUserManagementValidationAndLifecycle`；书面论证：用户名插入依赖 SQLite `UNIQUE` 约束兜底，错误映射区分唯一约束与其它数据库错误 |

## 9. 备份与恢复

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| B1 | 导出备份是带 `meta.format` 与 `meta.version` 的 JSON；恢复只接受匹配格式且版本在支持范围内的文件，空数据/错误格式拒绝 | `writeBackup`、`parseBackup`（`internal/httpapi/backup.go`） | 机器可检验：`TestBackupRestoreRejectsAFileThatIsNotABackup`、`TestBackupRoundTripDeletesAndRestores`；模糊测试：`FuzzParseBackup`（仅接受正确格式、返回非 nil） |
| B2 | 恢复是原子的：任何一行失败时整个恢复回滚，原数据不受影响 | `restoreBackup` | 机器可检验：`TestBackupRestoreIsAllOrNothing` |
| B3 | `replace` 恢复完整还原数据（含维保金额与项目资料）；`merge` 只补缺失行，不覆盖现有行；旧版不含维保金额表的备份可恢复 | `restoreBackup` | 机器可检验：`TestBackupRoundTripDeletesAndRestores`、`TestBackupMergeKeepsExistingRows`、`TestBackupRoundTripKeepsMaintenanceCosts` |
| B4 | 恢复不会锁死当前操作账号：当前登录用户的密码、管理员角色、会话保留 | `keepCurrentAccount` | 机器可检验：`TestBackupRestoreKeepsTheCurrentAccount` |
| B5 | 备份下载按字节保存、禁用缓存，响应头 `Content-Disposition` 带 UTF-8 中文文件名，前端 `download()` 读取 `res.blob()` 与 `Content-Disposition` | `exportBackup`、`web/static/app.js` | 机器可检验：`TestDownloadReadsTheResponseBody`、`TestBackupAnswersWithADownloadName`、`TestBackupDownloadIsNotCached` |
| B6 | 备份导出/恢复为管理员接口 | 路由 `requireAdmin` | 机器可检验：`TestBackupRequiresAdmin` |
| B7 | 恢复前自动生成的安全备份只能按合法文件名下载，`Cache-Control: no-store`，含路径穿越或未知文件名被拒绝（400/404）；备份恢复保留当前操作账号 | `downloadSafetyBackup`（`internal/httpapi/backup.go`）、`restoreBackup` | 机器可检验：`TestDeletesRetryAndSafetyBackupDownload`、`TestBackupRestoreKeepsTheCurrentAccount` |

## 10. 数据库迁移与并发

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| DB1 | 迁移按文件名顺序执行且记录在 `schema_migrations`，重复打开不会重复执行；打开后 `foreign_keys=1` | `db.Open`、`migrate` | 机器可检验：`TestOpenMigratesAndSeedsStrategies`、`TestOpenUpgradesOnlyOnce` |
| DB2 | 迁移 006 重建 `devices` 表时保留设备行、策略关联、出站消息关联，并保持外键级联/置空语义 | `006_device_costs_optional_project.sql`、`applyMigration` 的 `foreign-keys-off` 流程 | 机器可检验：`TestMigration006KeepsDevicesAndReferences` |
| DB3 | SQLite 使用单连接（`MaxOpenConns(1)`）；任何持有未关闭 `rows` 或事务时不得再查询同一连接，否则会自锁 | `db.Open` 及各查询函数 | 有回归守护：`TestStrategyListWithBoundTemplateDoesNotDeadlock`；书面约定：列表查询先关闭 rows 再查金额；`Scan` 在事务前完成收件人查询，事务内只执行预编译写入 |
| DB4 | 登录失败限流与首次启动配置/管理员初始化保持幂等或按预期限制 | `loginAllowed`、`cmd/maintenance-reminder` | 机器可检验：`TestPromptPasswordFailsAfterThreeAttempts`、`TestFirstRunWithoutCredentialsKeepsExistingAdmin`、`TestFirstRunWritesConfigAndSingleAdmin` |
| DB5 | 迁移 009 给空 `cron_expr` 的里程碑/月度策略补上午计划：里程碑为 `0 9 * * *`，月度为该策略 `monthly_day` 当天 09:00；周期循环策略保持空表达式以使用间隔触发；迁移只执行一次并记录在 `schema_migrations` | `009_strategy_schedules.sql`、`migrate` | 机器可检验：`TestDefaultStrategiesGetExplicitMorningSchedules`、`TestDefaultMilestoneDoesNotFireAtMidnight`、`TestDefaultStrategiesExposeAnExplicitSchedule` |
| DB6 | 迁移 010 将 001 种子策略（id 1/2/3 且名称与类型匹配）标记 `builtin=1`，用户策略保持 0；outbox 新增可空 `strategy_id` 并按 `strategy_name` 回填，删除策略时 `ON DELETE SET NULL` 保留历史记录；索引 `idx_outbox_strategy(strategy_id,id DESC)` 存在 | `010_notification_ux.sql`、`internal/scheduler/scheduler.go`、`internal/httpapi/data.go` | 机器可检验：`TestMigration010MarksBuiltinsAndBackfillsOutboxStrategyID`、`TestStrategyListCarriesBuiltinNextFiresRecipientsAndLastPush`、`TestDefaultMilestoneDoesNotFireAtMidnight`（断言新入队记录写入 `strategy_id`） |
| DB7 | 模板名称在数据库中大小写不敏感唯一：迁移 011 创建 `idx_push_templates_name_nocase`；打开旧库时若存在迁移前重名，先按 `副本`/`副本 N` 重命名后续副本且不撞已有名称，再建索引；迁移可重复打开且不改变数据；并发创建/复制由唯一索引最终裁决 | `011_unique_template_names.sql`、`prepareTemplateNames`（`internal/db/db.go`）、`copyTemplateHandler`/`saveTemplate`（`internal/httpapi/templates.go`） | 机器可检验：`TestMigration011DeduplicatesTemplateNamesAndAddsUniqueIndex`、`TestConcurrentTemplateCreateAndCopyKeepNamesUnique`（16 并发创建仅 1 成功、4 并发复制全部成功且名称唯一）、`TestTemplateReferencesCopyResetPreviewAndDuplicateName` |

## 11. 静态资源与前端

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| W1 | 内嵌 `app.js` 必须与后端接口字段同步；新增设备弹窗使用 `psRes.data`，项目信息与厂商选项标记存在；已有项目和新增项目模式均有项目信息展开/隐藏按钮且默认收起；设备信息区不含负责人/合同号重复输入框；列表负责人优先项目负责人 | `internal/httpapi/static_test.go` | 机器可检验：`TestStaticAssetsServeTheCurrentBuild`（守卫 `psRes.data`、`device-options`、`project_mode`、`toggleExistingProjectInfo`、`toggleNewProjectInfo`、`x.data.warnings` 等标记，并断言无 `name="owner"`/`name="contract_no"`）、`TestEditorAssetsAreServed`；前端仅静态标记检查，未执行真实浏览器交互 |
| W2 | 时间选择使用小时/分钟下拉并通过控件 `.value` 读取；`picked()` 使用全局正则替换所有选项 | `web/static/notifications.js` | 机器可检验：`TestScheduleControlsReadTheirValues` |
| W3 | 编辑器提供所有内置占位符按钮；页面按依赖顺序加载全部脚本 | `web/index.html`、`web/static/editor.js` | 机器可检验：`TestEditorAssetsAreServed`、`TestEditorOffersTheBuiltinMarkers` |
| W4 | 所有策略编辑界面统一：同样的触发方式选项（每月/每周/每天/自定义 Cron/周期循环）与「推什么内容」模板选择；新增策略默认每月 1 日 09:00，编辑无时间旧策略也落到具体定时间表，不再存在无时间「窗口」模式；提示行显示「推送时间：…，下次 …」 | `web/static/notifications.js` | 机器可检验：`TestStrategyEditorIsUnifiedAndShowsTheSchedule`（静态标记守卫）；未执行真实浏览器交互 |
| W5 | 通知页为「推送策略 / 推送模板」两个标签页，两个面板保留在 DOM 中，切换保留搜索/展开状态；策略卡片显示内置标记、触发、下次时间与未来 3 次、模板、接收人、渠道、最近推送结果，重复分钟顶部提示；预览默认折叠；模板卡片显示引用次数与引用策略，支持复制、5 份以上筛选、重置前 diff、重名校验和引用删除阻断；所有弹窗固定底部、焦点锁定、Esc、ARIA 关联与错误就地展示；全局 Toast 替代 `alert()`，删除/停用/重置保留确认；移动端控件纵排与触控尺寸 | `web/static/notifications.js`、`web/static/app.js`、`web/static/editor.js`、`web/static/strategy-editor.js`、`web/static/app.css`、`web/static/index.html` | 机器可检验：`TestNotificationUXAssets`（静态标记与禁止原生 `alert(/confirm(/prompt(`）、`TestStrategyEditorIsUnifiedAndShowsTheSchedule`、`TestScheduleControlsReadTheirValues`；未执行真实浏览器交互，斜杠/差异渲染与焦点行为为代码审查级验证 |
| W6 | 策略触发时间由服务端计算并返回时区、`describe`、`next` 与未来 3 次 `next_fires`；策略保存拒绝每月日期 29–31 日并返回明确 1–28 提示；策略重置仅允许 `builtin=1`，重置目标与当前内置模板内容一致；测试推送响应报告实际使用的 `channel`、`token_name`、`receiver`、`recipients`、`recipients_text` | `internal/httpapi/templates.go`、`data.go`、`testtarget.go`、`preview.go` | 机器可检验：`TestCronDescribeReturnsNextThreeAndTimezone`、`TestStrategySaveRejectsMonthlyDayOutsideOneToTwentyEight`、`TestStrategyResetPreviewAndReset`、`TestStrategyTestPushReportsActualReceiver`、`TestPreviewReportsWindowCount`；未对所有 IANA 时区做穷举 |
| W7 | 模板重名（不区分大小写）被拒绝；并发创建只成功一个、并发复制各自生成未占用名称；内置模板重置预览返回当前值与默认值；被策略引用的模板删除被拒并列出引用策略名，内置模板不可删除；所有模板可被任意策略选择 | `internal/httpapi/templates.go`、`internal/db/migrations/011_unique_template_names.sql` | 机器可检验：`TestTemplateReferencesCopyResetPreviewAndDuplicateName`、`TestPushTemplateCRUD`、`TestConcurrentTemplateCreateAndCopyKeepNamesUnique`、`TestMigration011DeduplicatesTemplateNamesAndAddsUniqueIndex`；书面论证：应用层 `COLLATE NOCASE` 预检查 + SQLite 唯一索引兜底，复制冲突时最多重试 20 次 |
| W8 | 主界面「测试推送」请求 `POST /strategies/{id}/test`（`auto_render:true` 或标题与正文均为空）时，服务端用策略绑定的实时模板与真实设备按预览逻辑渲染触发时会发送的标题/正文，响应含 `title`、`content`、`window_count`、`record_id`；策略主界面测试与编辑界面「测试当前内容」（携带 `strategy_id`）都以状态 `sent` 或 `failed` 写入 `notification_outbox` 并关联 `strategy_id`、`trigger_point`、令牌/渠道/接收人/流水号，成功测试写入 `sent_at` 与 `msg_id`，失败测试写入 `last_error`；新草稿策略无 `strategy_id` 时仅写系统日志 | `internal/httpapi/import.go`、`preview.go`、`testtarget.go`、`web/static/strategy-editor.js`、`web/static/notifications.js` | 机器可检验：`TestStrategyCardTestPushRendersRealMessageAndRecords`、`TestDraftStrategyTestPushRecordsAgainstExistingStrategy`、`TestFailedStrategyTestPushIsRecorded`、`TestStrategyTestPushReportsActualReceiver`、`TestStrategyTestPushUsesTheEditedTemplate`、`TestNotificationUXAssets`；无真实浏览器交互测试 |
| W9 | 系统设置页不再展示「推送默认设置」/全局 Token 表单，只保留令牌管理、账号管理与数据备份恢复；旧数据库中的 `push.*` 设置与全局 Token 后端仍兼容读取、掩码返回并被调度使用 | `web/static/app.js`、`internal/httpapi/data.go`、`internal/push` | 机器可检验：`TestNotificationUXAssets`（禁止旧表单标记、守卫 `令牌管理`/`新增令牌`/`tokenTable`）、`TestSettingsExposePushDefaults`、`TestGlobalPushTokenSettingsAreMaskedAndUsed`、`TestRejectedSettingsLeaveNothingSaved`；前端为静态契约检查 |

## 已知假设与验证边界

1. **不是形式化证明**：属性测试只跑固定随机种子和有限次数；fuzz 只做短时反例搜索；都只能提高置信度，不能证明所有输入都满足不变量。
2. **`stripDangerousTags` 不是完整 HTML 消毒器**：它只移除七类危险标签（成对和单个），不会移除事件属性（如 `onclick`）、`javascript:` URL 等。该行为由 `TestStripDangerousTagsRegression` 明确锁定；预览内容来自管理员编辑的模板与内部数据，不把该函数当作面向不可信公网的通用 HTML 清洗器。
3. **cron 时区与夏令时**：`Next`/`Matches` 按传入时间的 Location 计算；对不存在/重复的本地时间依赖 Go `time.Date` 的规范化行为，未对全部 IANA 时区的 DST 跳变做穷举测试。
4. **数据库约束是最终防线**：部分唯一性（项目内/单采 SN）、外键级联/置空、金额非负等依赖 SQLite schema；普通测试覆盖典型路径，未穷举所有并发事务交错。
5. **性能基准是单机微基准**：`go test -bench` 受机器负载影响；文档中的数字只代表本机同一环境下的相对变化，不是服务等级承诺。
6. **前端检查分为静态契约与 CI 浏览器回归**：`static_test.go` 确认拆分后的内嵌 JS 聚合包含关键代码片段并禁止原生阻塞对话框与旧全局推送表单，临时 Goja 解析器做语法解析；`tests/browser` 的 Playwright 用例在 CI 中启动隔离实例执行登录、看板、跟进、分页、移动端卡片与设置页检查。本机无 Node/浏览器运行时，本地未执行真实 DOM 交互。
7. **并发与迁移验证是有限实例测试**：模板唯一性在 SQLite 单连接 + 唯一索引下由数据库最终裁决，并发回归覆盖 16 路创建与 4 路复制及 15×12 黑盒压测，但未穷举所有分布式/多进程交错；迁移 011 的旧库重名清理有专门测试与生产副本验证，均不构成形式化证明。

## 12. 安全、凭据与可靠性（本轮加固）

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| S1 | 推送令牌（令牌表与用户绑定字段）新写入值使用 AES-256-GCM 信封 `enc:v1:`；无密钥时保持旧明文兼容；配置密钥后旧明文在启动时事务迁移，解密失败不静默清空；数据库、备份目录、安全副本、主密钥与锁文件权限分别为 0600/0700/0600 | `internal/secrets`、`internal/push/store.go`、`internal/httpapi/data.go`、`internal/httpapi/backup.go`、`internal/instance` | 机器可检验：`secrets_test.go`、`store_secrets_test.go`、`backup_enhancements_test.go`、`startup_safety_test.go`、`lock_unix_test.go`；隔离副本验证旧明文令牌变为 `enc:v1:` 且重启可解密读取 |
| S2 | 同一数据库只允许一个运行实例：非阻塞 `flock` 失败立即退出，释放锁保留锁文件，避免双实例重复推送 | `internal/instance/lock_unix.go`、`cmd/maintenance-reminder/main.go` | 机器可检验：`lock_unix_test.go`；隔离副本启动第二实例退出码 1 |
| S3 | 数据库拒绝高于程序支持版本的 schema；有待执行迁移时先生成 0600 快照，保留最近 5 份 | `internal/db/db.go` | 机器可检验：`startup_safety_test.go`；迁移前快照在临时目录实例验证 |
| S4 | 项目名称按 `lower(trim(name))` 唯一：迁移 012 建索引，旧库重复项重命名为「副本」保留设备归属；接口冲突返回 400 | `internal/db/migrations/012_unique_project_names.sql`、`internal/db/db.go`、`internal/httpapi/data.go` | 机器可检验：`startup_safety_test.go`、`verification_regression_test.go`；生产副本迁移前后行数一致 |
| S5 | 备份 JSON 含整文件 SHA-256 校验（兼容旧无校验和文件），篡改被拒；加密 `.mrbak` 使用 Argon2id 派生 + AES-256-GCM，密码错误/截断/篡改被拒且不改数据；安全副本名唯一、0600，安全下载只允许白名单文件名格式 | `internal/httpapi/backup.go`、`web/static/data.js` | 机器可检验：`backup_enhancements_test.go`、`backup_test.go`、`TestStaticAssetsAvoidInlineHandlersAndCarryNewPanels`；黑盒回归通过 |
| S6 | 改密、管理员重置密码或停用账号时撤销该用户全部 session；改密签发新 session 与新 CSRF；旧 cookie 与其它设备会话立即失效；未授权/未启用账号不能登录 | `internal/httpapi/data.go`、`server.go`、`web/static/app.js` | 机器可检验：`TestPasswordChangeRevokesAllSessionsAndRotatesCookie`、`TestAdminPasswordResetAndDisableRevokesUserSessions`；黑盒通过 |
| S7 | 响应带安全头与请求 ID：CSP 不允许内联脚本（静态资源无内联 `on*=` 或 `javascript:`）、`X-Frame-Options: DENY`、nosniff、Referrer-Policy、可信代理后 HTTPS 才下发 HSTS；敏感 API `no-store`；JSON 请求体超过 2MB 返回 413；登录限流按 IP/用户名/组合滑动窗口 | `internal/httpapi/middleware.go`、`server.go`、`ratelimit.go`、`web/static/*.js` | 机器可检验：`TestSecurityHeadersCSPHSTSAndJSONBodyLimit`、`TestStaticAssetsAvoidInlineHandlersAndCarryNewPanels`、`ratelimit_test.go`；黑盒通过 |
| S8 | 扫描与投递分离，投递每 15 秒拉取 outbox；停机后在 `reminder_catch_up_window` 内补发错过的 cron 分钟且同分钟去重；重试带 jitter，永久 PushPlus 错误标记「永久错误：」且不自动重试；过期 session 与超过 `retention_days` 的日志/尝试/已发送记录被清理，未发送记录保留 | `internal/scheduler/scheduler.go`、`internal/push/client.go` | 机器可检验：`reliability_test.go`、`retry_test.go`、`scan_reliability_test.go`；未做挂钟长跑 |
| S9 | 配置新增字段可解析/校验且 Save 往返不丢零值（`reminder_catch_up_window: 0`、`retention_days: 0` 不被默认值覆盖）；相对 TLS/密钥路径按配置目录解析；派生 `TrustedProxyNets` 不写入 YAML | `internal/config/config.go` | 机器可检验：`hardening_test.go`、`config_test.go` |
| S10 | 运维接口：`/api/health` 无鉴权返回数据库/迁移/outbox 就绪状态；`/api/system/status` 仅管理员可访问并返回队列、备份年龄、磁盘空间（备份目录不存在时回退数据库目录）、保留天数与补发窗口 | `internal/httpapi/health.go`、`server.go`、`web/static/app.js` | 机器可检验：`TestHealthAndSystemStatusReportOperatorInformation`；黑盒通过 |

## 13. 老板化看板、续保跟进与发布门禁（本轮改进）

| 编号 | 不变量 | 落点 | 验证 |
| --- | --- | --- | --- |
| O1 | 看板默认打开待处理事项：状态灯（提醒服务/推送/备份）带修复入口，四类互斥统计（已过期、30 天内、31–90 天、90 天后）按业务时区计算并给出规则说明；旧统计字段保持兼容；关注清单按紧迫度排序并含催办话术；月度图表补齐连续 12 个月且可下钻 | `internal/httpapi/stats.go`、`health.go`、`web/static/dashboard.js`、`app.css` | 机器可检验：`TestDashboardAttentionPagingAndFollowup`、`data_filter_test.go`；CI Playwright `owner-flows.spec.js` |
| O2 | `/api/devices` 默认仍返回数组；带 `paged=1`/分页参数时返回 `{items,total,limit,offset,page,page_size,has_more,summary}`，支持排序与新旧 bucket；页面分页/排序/移动端卡片化 | `internal/httpapi/data.go`、`web/static/devices.js`、`app.css` | 机器可检验：`TestDashboardAttentionPagingAndFollowup`、既有设备过滤测试；CI Playwright 设备页用例 |
| O3 | 续保跟进按设备保存（迁移 013），仅管理员可写，校验状态/金额/日期并写 `followup_updated` 审计；只读账号手机号/邮箱/备注/跟进金额与备注在项目、设备详情/列表、看板关注与月度清单中脱敏 | `internal/db/migrations/013_renewal_followups.sql`、`internal/httpapi/followups.go`、`privacy.go` | 机器可检验：`TestDashboardAttentionPagingAndFollowup`；只读 403 与脱敏断言 |
| O4 | 覆盖恢复必须提交确认词 `清空并恢复`（缺失/错误返回 400 `BACKUP_CONFIRM`），合并恢复不需要；备份导出/检查/恢复/安全副本下载与月度清单导出写审计；备份超 7 天标黄、超 14 天标红；`/api/system/status` 返回三盏灯、overall、alerts 与修复入口；卡死 `sending` 租约在投递开始时回收并计为告警 | `internal/httpapi/backup.go`、`health.go`、`scheduler.go`、`web/static/data.js`、`settings.js` | 机器可检验：`TestStatusLightsBackupGuardsAndAudit`、全部备份测试；CI Playwright 设置页用例 |
| O5 | 慢请求（默认 ≥800ms，可由 `MAINTENANCE_SLOW_REQUEST_MS` 调整）输出 `slow_request` Warn；请求/panic 日志中的密码、令牌、Authorization、Cookie、confirm 等敏感键值被替换为 `***` | `internal/httpapi/middleware.go` | 机器可检验：`TestRedactLogTextMasksCredentials` |
| O6 | 前端按职责拆为 `core.js`/`dashboard.js`/`devices.js`/`settings.js`/`app.js`，CSS 使用 `:root` 设计变量并支持打印；所有静态 JS 无原生 `alert/confirm/prompt` 且无旧全局推送表单；CI 运行 Go 1.26、阻断式 `govulncheck` 与 Playwright 浏览器回归 | `web/static/*.js`、`app.css`、`index.html`、`.github/workflows/ci.yml`、`tests/browser/` | 机器可检验：`TestStaticAssetsAvoidInlineHandlersAndCarryNewPanels`、`TestStaticAssetsServeTheCurrentBuild`、`TestEditorAssetsAreServed`、`TestNotificationUXAssets`、`TestDownloadReadsTheResponseBody`；Goja 语法解析；CI Playwright |
