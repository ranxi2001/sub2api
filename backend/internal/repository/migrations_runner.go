package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
)

// schemaMigrationsTableDDL 定义迁移记录表的 DDL。
// 该表用于跟踪已应用的迁移文件及其校验和。
// - filename: 迁移文件名，作为主键唯一标识每个迁移
// - checksum: 文件内容的 SHA256 哈希值，用于检测迁移文件是否被篡改
// - applied_at: 迁移应用时间戳
const schemaMigrationsTableDDL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	filename   TEXT PRIMARY KEY,
	checksum   TEXT NOT NULL,
	applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`

const atlasSchemaRevisionsTableDDL = `
CREATE TABLE IF NOT EXISTS atlas_schema_revisions (
	version TEXT PRIMARY KEY,
	description TEXT NOT NULL,
	type INTEGER NOT NULL,
	applied INTEGER NOT NULL DEFAULT 0,
	total INTEGER NOT NULL DEFAULT 0,
	executed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	execution_time BIGINT NOT NULL DEFAULT 0,
	error TEXT NULL,
	error_stmt TEXT NULL,
	hash TEXT NOT NULL DEFAULT '',
	partial_hashes TEXT[] NULL,
	operator_version TEXT NULL
);
`

// migrationsAdvisoryLockID 是用于序列化迁移操作的 PostgreSQL Advisory Lock ID。
// 在多实例部署场景下，该锁确保同一时间只有一个实例执行迁移。
// 任何稳定的 int64 值都可以，只要不与同一数据库中的其他锁冲突即可。
const migrationsAdvisoryLockID int64 = 694208311321144027
const migrationsLockRetryInterval = 500 * time.Millisecond
const nonTransactionalMigrationSuffix = "_notx.sql"
const paymentOrdersOutTradeNoUniqueMigration = "120_enforce_payment_orders_out_trade_no_unique_notx.sql"
const paymentOrdersOutTradeNoUniqueIndex = "paymentorder_out_trade_no_unique"
const schedulerOutboxPendingDedupKeyMigration = "153_scheduler_outbox_pending_dedup_key_index_notx.sql"
const schedulerOutboxPendingDedupKeyIndex = "idx_scheduler_outbox_pending_dedup_key"
const latestAPIKeyIPIndexMigration = "174_add_usage_logs_api_key_latest_ip_index_notx.sql"
const latestAPIKeyIPIndex = "idx_usage_logs_api_key_latest_ip"
const usageLogsUpstreamModelMismatchIndexMigration = "195_add_usage_log_upstream_model_mismatch_index_notx.sql"
const usageLogsUpstreamModelMismatchIndex = "idx_usage_logs_upstream_model_mismatch_created_at"
const usageLogsEffectiveModelIndexesMigration = "226_add_usage_log_effective_model_indexes_notx.sql"
const usageLogsEffectiveRequestedModelIndex = "idx_usage_logs_effective_requested_model_created"
const usageLogsEffectiveUpstreamModelIndex = "idx_usage_logs_effective_upstream_model_created"
const usageLogsUpstreamRequestIDIndexMigration = "233_add_usage_log_upstream_request_id_index_notx.sql"
const usageLogsUpstreamRequestIDIndex = "idx_usage_logs_upstream_request_id"
const usageLogsAPIKeyCostIndexMigration = "249_add_usage_logs_api_key_cost_index_notx.sql"
const usageLogsAPIKeyCostIndex = "idx_usage_logs_api_key_created_cost"
const usageLogsPlatformIndexMigration = "344_usage_log_platform_index_notx.sql"
const usageLogsPlatformIndex = "idx_usage_logs_platform_created"

type migrationChecksumCompatibilityRule struct {
	fileChecksum       string
	acceptedDBChecksum map[string]struct{}
	acceptedChecksums  map[string]struct{}
}

// migrationChecksumCompatibilityRules 仅用于兼容历史上误修改过的迁移文件 checksum。
// 规则必须同时匹配「迁移名 + 数据库 checksum + 当前文件 checksum」且两者都落在该迁移的已知版本集合内才会放行，
// 避免放宽全局校验，也允许将误改的历史 migration 回滚为已发布版本而不要求人工修 checksum。
var migrationChecksumCompatibilityRules = map[string]migrationChecksumCompatibilityRule{
	"054_drop_legacy_cache_columns.sql":                       newMigrationChecksumCompatibilityRule("82de761156e03876653e7a6a4eee883cd927847036f779b0b9f34c42a8af7a7d", "182c193f3359946cf094090cd9e57d5c3fd9abaffbc1e8fc378646b8a6fa12b4"),
	"061_add_usage_log_request_type.sql":                      newMigrationChecksumCompatibilityRule("66207e7aa5dd0429c2e2c0fabdaf79783ff157fa0af2e81adff2ee03790ec65c", "08a248652cbab7cfde147fc6ef8cda464f2477674e20b718312faa252e0481c0", "222b4a09c797c22e5922b6b172327c824f5463aaa8760e4f621bc5c22e2be0f3"),
	"109_auth_identity_compat_backfill.sql":                   newMigrationChecksumCompatibilityRule("0580b4602d85435edf9aca1633db580bb3932f26517f75134106f80275ec2ace", "551e498aa5616d2d91096e9d72cf9fb36e418ee22eacc557f8811cadbc9e20ee"),
	"110_pending_auth_and_provider_default_grants.sql":        newMigrationChecksumCompatibilityRule("32cf87ee787b1bb36b5c691367c96eee37518fa3eed6f3322cf68795e3745279", "e3d1f433be2b564cfbdc549adf98fce13c5c7b363ebc20fd05b765d0563b0925"),
	"112_add_payment_order_provider_key_snapshot.sql":         newMigrationChecksumCompatibilityRule("b75f8f56d39455682787696a3d92ad25b055444ca328fb7fca9a460a15d68d99", "ffd3e8a2c9295fa9cbefefd629a78268877e5b51bc970a82d9b3f46ec4ebd15e"),
	"115_auth_identity_legacy_external_backfill.sql":          newMigrationChecksumCompatibilityRule("022aadd97bb53e755f0cf7a3a957e0cb1a1353b0c39ec4de3234acd2871fd04f", "4cf39e508be9fd1a5aa41610cbbebeb80385c9adda45bf78a706de9db4f1385f"),
	"116_auth_identity_legacy_external_safety_reports.sql":    newMigrationChecksumCompatibilityRule("07edb09fa8d04ffb172b0621e3c22f4d1757d20a24ae267b3b36b087ab72d488", "f7757bd929ac67ffb08ce69fa4cf20fad39dbff9d5a5085fb2adabb7607e5877"),
	"118_wechat_dual_mode_and_auth_source_defaults.sql":       newMigrationChecksumCompatibilityRule("b54194d7a3e4fbf710e0a3590d22a2fe7966804c487052a356e0b55f53ef96b0", "e0cdf835d6c688d64100f483d31bc02ac9ebad414bf1837af239a84bf75b8227", "a38243ca0a72c3a01c0a92b7986423054d6133c0399441f853b99802852720fb"),
	"119_enforce_payment_orders_out_trade_no_unique.sql":      newMigrationChecksumCompatibilityRule("0bbe809ae48a9d811dabda1ba1c74955bd71c4a9cc610f9128816818dfa6c11e", "ebd2c67cce0116393fb4f1b5d5116a67c6aceb73820dfb5133d1ff6f36d72d34"),
	"120_enforce_payment_orders_out_trade_no_unique_notx.sql": newMigrationChecksumCompatibilityRule("34aadc0db59a4e390f92a12b73bd74642d9724f33124f73638ae00089ea5e074", "e77921f79d539bc24575cb9c16cbe566d2b23ce816190343d0a7568f6a3fcf61", "707431450603e70a43ce9fbd61e0c12fa67da4875158ccefabacea069587ab22", "04b082b5a239c525154fe9185d324ee2b05ff90da9297e10dba19f9be79aa59a"),
	"123_fix_legacy_auth_source_grant_on_signup_defaults.sql": newMigrationChecksumCompatibilityRule("2ce43c2cd89e9f9e1febd34a407ed9e84d177386c5544b6f02c1f58a21129f57", "6cd33422f215dcd1f486ab6f35c0ea5805d9ca69bb25906d94bc649156657145"),
	"159_batch_image_foundation.sql":                          newMigrationChecksumCompatibilityRule("d902b70982025ec519749faf058aab7631e82c3f48167b9a4ae4db718eb72cce", "82da85b5d98e67a0507647b873a40373e84538e4adafdeed6767c0ac8b6570b2"),
	"161_batch_image_pricing_snapshot.sql":                    newMigrationChecksumCompatibilityRule("4012af3e43636cb6af22e0176d59d1fcc70615c0f310194329461ae462c4fbd6", "96d915c9b7a6941ae99039e0ff3f1a61481eb9bddd933d11c6fadb2274554e87"),
	// 195 originally seeded mode=v2; flipped to v1 (safe default / opt-in v2). Existing DBs
	// that already applied the v2 seed keep their row and the historical checksum.
	"195_channel_monitor_mode.sql": newMigrationChecksumCompatibilityRule("13f3792f3e3e53ee96e26415c884cf8062c77172824b54fcc9a8c0c2b1f185ec", "4c74fe33ef2274cc72e1bb49671e651274532c034b29f5b2982c2a4c88d101a6"),
	// 220 originally cleared video prices for all non-grok platforms (including composite);
	// composite is now preserved because it may route to Grok accounts.
	"220_clear_non_grok_video_generation_config.sql": newMigrationChecksumCompatibilityRule("85e320b9ec64f2d3fcd8cf705b2b4e76a7b49f7a57140c14bff97f32691c818b", "3da48c8fdffe6390325f43d08b8e353e0a365df43d44a78dbbe655d0deb18402"),
	"219_group_search_price_per_1k.sql":              newMigrationChecksumCompatibilityRule("e86786ebcc3b14206fd2d321380a4e50e80cdadbfcf4962c639255e6a14008db", "df6ffd71b97e30ec2c8fe7b95e15783042dea58c553e32701ee7c42a5619af80"),
	"218_group_audio_voice_pricing.sql":              newMigrationChecksumCompatibilityRule("40ee9f3a2af0e0a5e99dabc878fd0fe98be1011f26bcfcefcac7197f7081f0e7", "c2a5e5b4ffd6968ad1c10593289fbc11192cdea19fec3ed9bce3a84eff9a8351"),
}

// Known renames from this fork history, pinned to both old journal checksum
// and current file bytes. Only equivalent SQL can substitute the current row.
type renamedMigration struct {
	equivalent   bool
	previousName string
	fileChecksum string
	checksum     string
}

var renamedMigrations = map[string]renamedMigration{
	"406_group_forced_tier_oauth_only.sql":                  {previousName: "406_group_ultrafast_oauth_only.sql", fileChecksum: "dde281736d586269f63bf00448a1adc207791d5cf65035abe368baa0fcf91ec7", checksum: "fc580d198625cdfbc19a1a2051167f4738c0c41b59be4d78ed2c45c454d450a8", equivalent: false},                   // 7798c558a
	"402_free_service_tier_statistics.sql":                  {previousName: "402_profit_standard_tier_cost.sql", fileChecksum: "56f14bdf26247959db0fa14b6a9a64f5c7db746ea75ae907d35cec43ac0ab3c4", checksum: "509f714c90341830fc5ae3869ed2b92cb72b61302ed20d965dc4586335b12bfe", equivalent: false},                    // 77ac393fd
	"395_account_usage_unit_rate_cost.sql":                  {previousName: "394_account_usage_unit_rate_cost.sql", fileChecksum: "2470e626fd152c7d14ed22dc0e23bfa375504dcefd876454ea87eef15a247f9e", checksum: "6cab8bcc3cef8bfe3601a9119c2b32c09e557206a4869020ca43c9a05267794d", equivalent: true},                  // 386252689
	"394_domestic_route_probe.sql":                          {previousName: "393_domestic_route_probe.sql", fileChecksum: "f50ad5bb39d9114f8c50f612594b40cc219fd88c7ed25486d5ae6aef551a21f9", checksum: "b5ced545721f5441afc78497350ca131de051da28b976cb3bfeaad52faf8537d", equivalent: true},                          // 8010420f9
	"392_usage_procurement_cost_snapshot.sql":               {previousName: "391_usage_procurement_cost_snapshot.sql", fileChecksum: "896d73184405fde76e9dfb51573bf300a7f98309e63d1998f6c6550c3cbac786", checksum: "862c410933a428fc96d6feb2b816cfb0e38a89e7479ce1c09cfb1eedc08c875c", equivalent: true},               // fb1ad20df
	"391_oauth_429_observation_fences.sql":                  {previousName: "390_oauth_429_observation_fences.sql", fileChecksum: "a0a112c83f0f2df3e9305b818b364dc254e8e293ba47f304868c6adfeae4370c", checksum: "abce30669d3f9a87538331d712fef1e4d8c898461af5812c986d73e203369de4", equivalent: false},                 // 073284091
	"331_balance_forecast.sql":                              {previousName: "327_balance_forecast.sql", fileChecksum: "e0fa9b712f850af550604bc9a0832c2d4a9fa8d31cbcb974ed9e539a1b80c5f8", checksum: "7ad51d24c1e147378615b4088ad5bdca091101c058be1fd8f549cee348776f0d", equivalent: true},                              // c68a87e6f
	"312_upstream_channel_entities.sql":                     {previousName: "313_upstream_channel_entities.sql", fileChecksum: "aa720cdd57b42af7f55be55cd78354b2f6babab36dca2bcbb3a27bd5b9749b59", checksum: "d49e8ef92eccb92a6a4f587a65118a0c9600e4edb1028ff711fad5b0c0cfc130", equivalent: false},                    // a1c056a8f
	"270_drop_platform_check_constraints.sql":               {previousName: "242_drop_platform_check_constraints.sql", fileChecksum: "89b9ca37806f5725fd01cd3b45d006c119d34820e29e1b8a90c0a8ba461db5bb", checksum: "a7725f31f637208d200e0f37d5270e9f263743d99fa9e4f1bb9a7387e8be5a61", equivalent: true},               // 30dc573f3
	"247_account_quality_ops.sql":                           {previousName: "245_account_quality_ops.sql", fileChecksum: "26deb0aad7269400764cad434d42e73438ea88162e934ce4f441307bf3a1f6ab", checksum: "ab15bf8962ce1e2e885e5b0497c40451cb7ac1bdf1d16831df41944f143d07fb", equivalent: true},                           // d05eb06e9
	"237_add_minimax_platform.sql":                          {previousName: "235_add_minimax_platform.sql", fileChecksum: "9bf4623f1f82f7b18f8ebc25f7205be6eebd5ed221e4c4be94b531131e479b64", checksum: "f4c73d2dbce114ca7ade1aac51998c3465490f4f3c9b3e868e53590f3fa8601b", equivalent: true},                          // 3495635a5
	"188_allow_live_usage_request_type.sql":                 {previousName: "186_allow_live_usage_request_type.sql", fileChecksum: "560621f05d6eac1aac605d9b096a24de62c8fe000f6778184fa4c1e8dfeffddd", checksum: "0233dba07a75bd9c740402a64e3af75c2a3884dfc8c4b63145df115e716fd35e", equivalent: true},                 // 7acc13a29
	"189_add_group_allow_live.sql":                          {previousName: "187_add_group_allow_live.sql", fileChecksum: "1544ee2544101619e3cc08f9246f5d524122f807f164cff6c1081c17c8880e2c", checksum: "51172b10c160e7f560346dbaf736dc8e92feb793cd00169f5fb876c399460862", equivalent: true},                          // 7acc13a29
	"152_scheduler_outbox_dedup_key.sql":                    {previousName: "151_scheduler_outbox_dedup_key.sql", fileChecksum: "7a64fd2907f880615eaaf0270ce4634c8c199d2b98985f6b7d9b70550ec21724", checksum: "1a5a86bc3c986483ab286bd617ca69f1e80547bf7d7a7122fdbcded0fd7f68dd", equivalent: true},                    // 1fdbe52f9
	"153_scheduler_outbox_pending_dedup_key_index_notx.sql": {previousName: "152_scheduler_outbox_pending_dedup_key_index_notx.sql", fileChecksum: "a1a524b1a1ab1cdc12a7f8400b9dba8cc983e07a2b6cccec27b5d1a272133796", checksum: "531f5c5c7f91d08d9881e1a5b9a275a090ee9924a731d1c4113df3f19454117e", equivalent: true}, // 1fdbe52f9
	"092_payment_orders.sql":                                {previousName: "090_payment_orders.sql", fileChecksum: "f4fa67bd0b246eb04b70ec23d2bcf5d1fc16f546c030a0df66fc2a6f3276f317", checksum: "798710c7f324021cbc913fe7edf0cde786c6832c89c16b66b55691ab09d8fb24", equivalent: true},                                // e1547d783
	"093_payment_audit_logs.sql":                            {previousName: "091_payment_audit_logs.sql", fileChecksum: "fefa3b74154e5a26784e30ec4a738474fc217edd0e48a97e03914146b40f7f8a", checksum: "f1817214462dbca5f8a101728cba5c9c141da167ab25b1d582eb7d725aa6f9c3", equivalent: true},                            // e1547d783
	"094_removed_payment_channels.sql":                      {previousName: "092_removed_payment_channels.sql", fileChecksum: "513c2ca43b4f050fa87b67b333feb9ee0ed5d736467e0f46b3fc34886ff7e1a9", checksum: "8655cbb69835beac545e4b98d17498f1b1215fcd14f9c7e6b80f789ea8515db1", equivalent: true},                      // e1547d783
	"095_subscription_plans.sql":                            {previousName: "093_subscription_plans.sql", fileChecksum: "04121da82dd1f943c9414ec97921dc1b7217da7717bd0582c4647f77ae4cc34e", checksum: "b81539b3bc5d4585d2e854329c60b23d020744db8c9bf6392dc43550a2924f24", equivalent: true},                            // e1547d783
	"096_payment_provider_instances.sql":                    {previousName: "094_payment_provider_instances.sql", fileChecksum: "680c46cd2b1917e985823bc433b7c053910b164f41ee764aceef433fe2830191", checksum: "bbbeb7105344ff93a717054dc3d2cfbadf21f8a17034f232e3cf68a523cd3543", equivalent: true},                    // e1547d783
	"098_migrate_purchase_subscription_to_custom_menu.sql":  {previousName: "096_migrate_purchase_subscription_to_custom_menu.sql", fileChecksum: "192dde1129d0205619e6997f416b5a7141917107677d44ef8601efefa4372f11", checksum: "da103effd6affebe41a27af457983eadf0e610d73294984e223dbba68ffdbd04", equivalent: true},  // e1547d783
	"100_remove_easypay_from_enabled_payment_types.sql":     {previousName: "098_remove_easypay_from_enabled_payment_types.sql", fileChecksum: "ccbc6f34dddd025e0eba3e17dd72d37a52bac6ba8b550fff0b59a229e4290bee", checksum: "9d8fb482beab73a952d689def49670be834788d53b5bb274dd33ad70f128d8d7", equivalent: true},     // e1547d783
	"101_add_payment_mode.sql":                              {previousName: "099_add_payment_mode.sql", fileChecksum: "acc645d43ca517904364e627244128a4124e50dd17b1ec092ab29c0b9e57333f", checksum: "3f7ff2671954f5af21dda2bf499bd12eb6a1214b80c065a89927a85d72ca4426", equivalent: true},                              // e1547d783
	"102_add_out_trade_no_to_payment_orders.sql":            {previousName: "100_add_out_trade_no_to_payment_orders.sql", fileChecksum: "6624aa0b8ad4cb23c89007d969482e6e94fc327390b6889018e01b0d6d2880e3", checksum: "1197c42b7f80e50f3c3b8eaf0cd9ec297d3c1e3cb54596f2d09e038ec2514465", equivalent: true},            // e1547d783
	"042b_add_ops_system_metrics_switch_count.sql":          {previousName: "042_add_ops_system_metrics_switch_count.sql", fileChecksum: "d04d174f348f00da238da0de653fee4b41c2c0b4cc4d33789b37746a23275710", checksum: "ee5428fb36a497799cb92ceffbbdc8e257a6e0c27aaae072152cac9bbc4d7dd8", equivalent: true},           // 0170d19fa
	"043b_add_group_invalid_request_fallback.sql":           {previousName: "043_add_group_invalid_request_fallback.sql", fileChecksum: "9f196fa7c92f03ae9c98e8e2f20791bf7c955b118df9c3175fcdb960d1b0951b", checksum: "7667812b71f86bb010afd0807c709c2415ca585d08995967982def2b35b46b9d", equivalent: true},            // 0170d19fa
	"044b_add_group_mcp_xml_inject.sql":                     {previousName: "044_add_group_mcp_xml_inject.sql", fileChecksum: "8969af294cc9fc76d4e8295d81b4d580a2bae76cb0f29ffc6d52cb37960f45ee", checksum: "944e8ed8950dc9c2cf95ee62bcf342ea2e15a771895b43da87efec85db921c31", equivalent: true},                      // 0170d19fa
	"033_ops_monitoring_vnext.sql":                          {previousName: "030_ops_monitoring_vnext.sql", fileChecksum: "d268069183ad83d28de52ff05c357fa04ad473252d0d63f49f7e4486d57c70fb", checksum: "accf363544d187aecad4f1c68fe34118f86d1a931465e66490c530d3f3f1106d", equivalent: true},                          // 13ae0ce7b
	"024_add_gemini_tier_id.sql":                            {previousName: "017_add_gemini_tier_id.sql", fileChecksum: "bcf6e0023649eb6d693a78744eb9b8016704f713488c23f27d4caeb3e6a6d4d0", checksum: "f05d07557ab8a33379ab3b374cde6bb7f0df363824914de59a613a875f1ca097", equivalent: false},                           // 48764e15a
}

func (r renamedMigration) checkHistory(name, recordedChecksum string) error {
	if recordedChecksum != r.checksum {
		return fmt.Errorf("migration %s checksum mismatch for previous name %s (db=%s expected=%s)",
			name, r.previousName, recordedChecksum, r.checksum)
	}
	return nil
}

// readMigrationSQL preserves the journal's TrimSpace checksum convention.
// A known rename must still match its original SQL, even if the new file
// was accidentally left empty or the database has no record yet.
func readMigrationSQL(fsys fs.FS, name string) (content, checksum string, err error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", "", fmt.Errorf("read migration %s: %w", name, err)
	}
	content = strings.TrimSpace(string(data))
	sum := sha256.Sum256([]byte(content))
	checksum = hex.EncodeToString(sum[:])
	if rename, known := renamedMigrations[name]; known {
		fileSum := sha256.Sum256(data)
		fileChecksum := hex.EncodeToString(fileSum[:])
		if fileChecksum != rename.fileChecksum {
			return "", "", fmt.Errorf("migration %s checksum mismatch for renamed file (file=%s expected=%s)", name, fileChecksum, rename.fileChecksum)
		}
	}
	return content, checksum, nil
}

// ApplyMigrations 将嵌入的 SQL 迁移文件应用到指定的数据库。
//
// 该函数可以在每次应用启动时安全调用：
// - 已应用的迁移会被自动跳过（通过校验 filename 判断）
// - 如果迁移文件内容被修改（checksum 不匹配），会返回错误
// - 使用 PostgreSQL Advisory Lock 确保多实例并发安全
//
// 参数：
//   - ctx: 上下文，用于超时控制和取消
//   - db: 数据库连接
//
// 返回：
//   - error: 迁移过程中的任何错误
func ApplyMigrations(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("nil sql db")
	}
	return applyMigrationsFS(ctx, db, migrations.FS)
}

// CheckMigrations performs a read-only comparison between the embedded
// migration set and schema_migrations. Unknown history fails closed; only
// checksum-verified renames and the existing checksum allowlist are accepted.
func CheckMigrations(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("nil sql db")
	}
	return checkMigrationsFS(ctx, db, migrations.FS)
}

func checkMigrationsFS(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	if db == nil {
		return errors.New("nil sql db")
	}

	// PostgreSQL enforces read-only even if a future code change accidentally
	// attempts DDL, seeding, Atlas alignment, or history repair here.
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin read-only migration check: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked bool
	if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock_shared($1)", migrationsAdvisoryLockID).Scan(&locked); err != nil {
		return fmt.Errorf("check migration lock: %w", err)
	}
	if !locked {
		return errors.New("database migration is in progress; retry validation after the migrator exits")
	}
	rows, err := tx.QueryContext(ctx, "SELECT filename, checksum FROM schema_migrations")
	if err != nil {
		return fmt.Errorf("read schema_migrations (run migrations before starting in validate mode): %w", err)
	}
	defer func() { _ = rows.Close() }()

	applied := make(map[string]string)
	for rows.Next() {
		var name, checksum string
		if err := rows.Scan(&name, &checksum); err != nil {
			return fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[name] = checksum
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate schema_migrations: %w", err)
	}

	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(files)

	var pending []string
	recognized := make(map[string]bool)
	for _, name := range files {
		content, fileChecksum, err := readMigrationSQL(fsys, name)
		if err != nil {
			return err
		}
		if content == "" {
			continue
		}
		recognized[name] = true
		previousFound := false
		if rename, known := renamedMigrations[name]; known {
			if previous, found := applied[rename.previousName]; found {
				if err := rename.checkHistory(name, previous); err != nil {
					return err
				}
				recognized[rename.previousName] = true
				previousFound = rename.equivalent
			}
		}
		dbChecksum, ok := applied[name]
		if !ok {
			if !previousFound {
				pending = append(pending, name)
			}
			continue
		}
		if dbChecksum != fileChecksum && !isMigrationChecksumCompatible(name, dbChecksum, fileChecksum) {
			return fmt.Errorf("migration %s checksum mismatch (db=%s file=%s)", name, dbChecksum, fileChecksum)
		}
	}
	var unknown []string
	for name := range applied {
		if !recognized[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		return fmt.Errorf("database has unknown applied migration(s): %s; use the matching binary or review migration history", strings.Join(unknown, ", "))
	}
	if len(pending) > 0 {
		return fmt.Errorf("database has %d pending migration(s): %s; run -migrate-only first", len(pending), strings.Join(pending, ", "))
	}

	return nil
}

// applyMigrationsFS 是迁移执行的核心实现。
// 它从指定的文件系统读取 SQL 迁移文件并按顺序应用。
//
// 迁移执行流程：
//  1. 获取 PostgreSQL Advisory Lock，防止多实例并发迁移
//  2. 确保 schema_migrations 表存在
//  3. 按文件名排序读取所有 .sql 文件
//  4. 对于每个迁移文件：
//     - 计算文件内容的 SHA256 校验和
//     - 检查该迁移是否已应用（通过 filename 查询）
//     - 如果已应用，验证校验和是否匹配
//     - 如果未应用，在事务中执行迁移并记录
//  5. 释放 Advisory Lock
//
// 参数：
//   - ctx: 上下文
//   - db: 数据库连接
//   - fsys: 包含迁移文件的文件系统（通常是 embed.FS）
func applyMigrationsFS(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	if db == nil {
		return errors.New("nil sql db")
	}

	// 获取分布式锁，确保多实例部署时只有一个实例执行迁移。
	// 这是 PostgreSQL 特有的 Advisory Lock 机制。
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migrations lock connection: %w", err)
	}
	defer func() { _ = lockConn.Close() }()
	if err := pgAdvisoryLock(ctx, lockConn); err != nil {
		return err
	}
	defer func() {
		// 无论迁移是否成功，都要释放锁。
		// 独立超时确保原 ctx 取消后仍会尝试释放，但数据库链路异常不会
		// 无限阻塞进程退出。
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = pgAdvisoryUnlock(unlockCtx, lockConn)
	}()

	// 创建迁移记录表（如果不存在）。
	// 该表记录所有已应用的迁移及其校验和。
	if _, err := lockConn.ExecContext(ctx, schemaMigrationsTableDDL); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	// 自动对齐 Atlas 基线（如果检测到 legacy schema_migrations 且缺失 atlas_schema_revisions）。
	if err := ensureAtlasBaselineAligned(ctx, lockConn, fsys); err != nil {
		return err
	}

	// 获取所有 .sql 迁移文件并按文件名排序。
	// 命名规范：使用零填充数字前缀（如 001_init.sql, 002_add_users.sql）。
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(files) // 确保按文件名顺序执行迁移

	for _, name := range files {
		// 读取迁移文件内容
		contentBytes, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		content := strings.TrimSpace(string(contentBytes))
		if content == "" {
			continue // 跳过空文件
		}

		// 计算文件内容的 SHA256 校验和，用于检测文件是否被修改。
		// 这是一种防篡改机制：如果有人修改了已应用的迁移文件，系统会拒绝启动。
		sum := sha256.Sum256([]byte(content))
		checksum := hex.EncodeToString(sum[:])

		// 检查该迁移是否已经应用
		var existing string
		rowErr := lockConn.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations WHERE filename = $1", name).Scan(&existing)
		if rowErr == nil {
			// 迁移已应用，验证校验和是否匹配
			if existing != checksum {
				// 兼容特定历史误改场景（仅白名单规则），其余仍保持严格不可变约束。
				if isMigrationChecksumCompatible(name, existing, checksum) {
					continue
				}
				// 校验和不匹配意味着迁移文件在应用后被修改，这是危险的。
				// 正确的做法是创建新的迁移文件来进行变更。
				return fmt.Errorf(
					"migration %s checksum mismatch (db=%s file=%s)\n"+
						"This means the migration file was modified after being applied to the database.\n"+
						"Solutions:\n"+
						"  1. Revert to original: git log --oneline -- migrations/%s && git checkout <commit> -- migrations/%s\n"+
						"  2. For new changes, create a new migration file instead of modifying existing ones\n"+
						"Note: Modifying applied migrations breaks the immutability principle and can cause inconsistencies across environments",
					name, existing, checksum, name, name,
				)
			}
			continue // 迁移已应用且校验和匹配，跳过
		}
		if !errors.Is(rowErr, sql.ErrNoRows) {
			return fmt.Errorf("check migration %s: %w", name, rowErr)
		}

		nonTx, err := validateMigrationExecutionMode(name, content)
		if err != nil {
			return fmt.Errorf("validate migration %s: %w", name, err)
		}

		if nonTx {
			if err := prepareNonTransactionalMigration(ctx, lockConn, name); err != nil {
				return fmt.Errorf("prepare migration %s: %w", name, err)
			}

			// *_notx.sql：用于 CREATE/DROP INDEX CONCURRENTLY 场景，必须非事务执行。
			// 逐条语句执行，避免将多条 CONCURRENTLY 语句放入同一个隐式事务块。
			statements := splitSQLStatements(content)
			for i, stmt := range statements {
				trimmed := strings.TrimSpace(stmt)
				if trimmed == "" {
					continue
				}
				if stripSQLLineComment(trimmed) == "" {
					continue
				}
				if _, err := lockConn.ExecContext(ctx, trimmed); err != nil {
					return fmt.Errorf("apply migration %s (non-tx statement %d): %w", name, i+1, err)
				}
			}
			if _, err := lockConn.ExecContext(ctx, "INSERT INTO schema_migrations (filename, checksum) VALUES ($1, $2)", name, checksum); err != nil {
				return fmt.Errorf("record migration %s (non-tx): %w", name, err)
			}
			continue
		}

		// 默认迁移在事务中执行，确保原子性：要么完全成功，要么完全回滚。
		tx, err := lockConn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}

		// 执行迁移 SQL
		if _, err := tx.ExecContext(ctx, content); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}

		// 记录迁移已完成，保存文件名和校验和
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (filename, checksum) VALUES ($1, $2)", name, checksum); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}

		// 提交事务
		if err := tx.Commit(); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}

	return nil
}

type migrationConnection interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

func prepareNonTransactionalMigration(ctx context.Context, db migrationConnection, name string) error {
	switch name {
	case paymentOrdersOutTradeNoUniqueMigration:
		return preparePaymentOrdersOutTradeNoUniqueMigration(ctx, db)
	case schedulerOutboxPendingDedupKeyMigration:
		return dropInvalidIndexIfPresent(ctx, db, schedulerOutboxPendingDedupKeyIndex)
	case latestAPIKeyIPIndexMigration:
		return dropInvalidIndexIfPresent(ctx, db, latestAPIKeyIPIndex)
	case usageLogsUpstreamModelMismatchIndexMigration:
		return dropInvalidIndexIfPresent(ctx, db, usageLogsUpstreamModelMismatchIndex)
	case usageLogsEffectiveModelIndexesMigration:
		for _, indexName := range []string{usageLogsEffectiveRequestedModelIndex, usageLogsEffectiveUpstreamModelIndex} {
			if err := dropInvalidIndexIfPresent(ctx, db, indexName); err != nil {
				return err
			}
		}
		return nil
	case usageLogsUpstreamRequestIDIndexMigration:
		return dropInvalidIndexIfPresent(ctx, db, usageLogsUpstreamRequestIDIndex)
	case usageLogsPlatformIndexMigration:
		return dropInvalidIndexIfPresent(ctx, db, usageLogsPlatformIndex)
	case usageLogsAPIKeyCostIndexMigration:
		return dropInvalidIndexIfPresent(ctx, db, usageLogsAPIKeyCostIndex)
	default:
		return nil
	}
}

func preparePaymentOrdersOutTradeNoUniqueMigration(ctx context.Context, db migrationConnection) error {
	duplicates, err := findDuplicatePaymentOrderOutTradeNos(ctx, db)
	if err != nil {
		return fmt.Errorf("precheck duplicate out_trade_no: %w", err)
	}
	if len(duplicates) > 0 {
		return fmt.Errorf(
			"duplicate out_trade_no values block %s; remediate duplicates before retrying: %s",
			paymentOrdersOutTradeNoUniqueMigration,
			strings.Join(duplicates, ", "),
		)
	}

	return dropInvalidIndexIfPresent(ctx, db, paymentOrdersOutTradeNoUniqueIndex)
}

func dropInvalidIndexIfPresent(ctx context.Context, db migrationConnection, indexName string) error {
	invalid, err := indexIsInvalid(ctx, db, indexName)
	if err != nil {
		return fmt.Errorf("check invalid index %s: %w", indexName, err)
	}
	if !invalid {
		return nil
	}

	if _, err := db.ExecContext(ctx, fmt.Sprintf("DROP INDEX CONCURRENTLY IF EXISTS %s", indexName)); err != nil {
		return fmt.Errorf("drop invalid index %s: %w", indexName, err)
	}
	return nil
}

func findDuplicatePaymentOrderOutTradeNos(ctx context.Context, db migrationConnection) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT out_trade_no, COUNT(*) AS duplicate_count
		FROM payment_orders
		WHERE out_trade_no <> ''
		GROUP BY out_trade_no
		HAVING COUNT(*) > 1
		ORDER BY duplicate_count DESC, out_trade_no
		LIMIT 5
	`)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = rows.Close()
	}()

	duplicates := make([]string, 0, 5)
	for rows.Next() {
		var outTradeNo string
		var duplicateCount int
		if err := rows.Scan(&outTradeNo, &duplicateCount); err != nil {
			return nil, err
		}
		duplicates = append(duplicates, fmt.Sprintf("%s (count=%d)", outTradeNo, duplicateCount))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return duplicates, nil
}

func indexIsInvalid(ctx context.Context, db migrationConnection, indexName string) (bool, error) {
	var invalid bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_class idx
			JOIN pg_namespace ns ON ns.oid = idx.relnamespace
			JOIN pg_index i ON i.indexrelid = idx.oid
			WHERE ns.nspname = 'public'
			  AND idx.relname = $1
			  AND NOT i.indisvalid
		)
	`, indexName).Scan(&invalid)
	return invalid, err
}

func ensureAtlasBaselineAligned(ctx context.Context, db migrationConnection, fsys fs.FS) error {
	hasLegacy, err := tableExists(ctx, db, "schema_migrations")
	if err != nil {
		return fmt.Errorf("check schema_migrations: %w", err)
	}
	if !hasLegacy {
		return nil
	}

	hasAtlas, err := tableExists(ctx, db, "atlas_schema_revisions")
	if err != nil {
		return fmt.Errorf("check atlas_schema_revisions: %w", err)
	}
	if !hasAtlas {
		if _, err := db.ExecContext(ctx, atlasSchemaRevisionsTableDDL); err != nil {
			return fmt.Errorf("create atlas_schema_revisions: %w", err)
		}
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM atlas_schema_revisions").Scan(&count); err != nil {
		return fmt.Errorf("count atlas_schema_revisions: %w", err)
	}
	if count > 0 {
		return nil
	}

	version, description, hash, err := latestMigrationBaseline(fsys)
	if err != nil {
		return fmt.Errorf("atlas baseline version: %w", err)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO atlas_schema_revisions (version, description, type, applied, total, executed_at, execution_time, hash)
		VALUES ($1, $2, $3, 0, 0, NOW(), 0, $4)
	`, version, description, 1, hash); err != nil {
		return fmt.Errorf("insert atlas baseline: %w", err)
	}
	return nil
}

func tableExists(ctx context.Context, db migrationConnection, tableName string) (bool, error) {
	var exists bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = $1
		)
	`, tableName).Scan(&exists)
	return exists, err
}

func latestMigrationBaseline(fsys fs.FS) (string, string, string, error) {
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return "", "", "", err
	}
	if len(files) == 0 {
		return "baseline", "baseline", "", nil
	}
	sort.Strings(files)
	name := files[len(files)-1]
	contentBytes, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", "", "", err
	}
	content := strings.TrimSpace(string(contentBytes))
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	version := strings.TrimSuffix(name, ".sql")
	return version, version, hash, nil
}

func checksumSet(values ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

func newMigrationChecksumCompatibilityRule(fileChecksum string, acceptedDBChecksums ...string) migrationChecksumCompatibilityRule {
	return migrationChecksumCompatibilityRule{
		fileChecksum:       fileChecksum,
		acceptedDBChecksum: checksumSet(acceptedDBChecksums...),
		acceptedChecksums:  checksumSet(append([]string{fileChecksum}, acceptedDBChecksums...)...),
	}
}

func isMigrationChecksumCompatible(name, dbChecksum, fileChecksum string) bool {
	rule, ok := migrationChecksumCompatibilityRules[name]
	if !ok {
		return false
	}
	_, dbOK := rule.acceptedChecksums[dbChecksum]
	if !dbOK {
		return false
	}
	_, fileOK := rule.acceptedChecksums[fileChecksum]
	return fileOK
}

func validateMigrationExecutionMode(name, content string) (bool, error) {
	normalizedName := strings.ToLower(strings.TrimSpace(name))
	upperContent := strings.ToUpper(content)
	nonTx := strings.HasSuffix(normalizedName, nonTransactionalMigrationSuffix)

	if !nonTx {
		if strings.Contains(upperContent, "CONCURRENTLY") {
			return false, errors.New("CONCURRENTLY statements must be placed in *_notx.sql migrations")
		}
		return false, nil
	}

	if strings.Contains(upperContent, "BEGIN") || strings.Contains(upperContent, "COMMIT") || strings.Contains(upperContent, "ROLLBACK") {
		return false, errors.New("*_notx.sql must not contain transaction control statements (BEGIN/COMMIT/ROLLBACK)")
	}

	statements := splitSQLStatements(content)
	for _, stmt := range statements {
		normalizedStmt := strings.ToUpper(stripSQLLineComment(strings.TrimSpace(stmt)))
		if normalizedStmt == "" {
			continue
		}

		if strings.Contains(normalizedStmt, "CONCURRENTLY") {
			isCreateIndex := strings.Contains(normalizedStmt, "CREATE") && strings.Contains(normalizedStmt, "INDEX")
			isDropIndex := strings.Contains(normalizedStmt, "DROP") && strings.Contains(normalizedStmt, "INDEX")
			if !isCreateIndex && !isDropIndex {
				return false, errors.New("*_notx.sql currently only supports CREATE/DROP INDEX CONCURRENTLY statements")
			}
			if isCreateIndex && !strings.Contains(normalizedStmt, "IF NOT EXISTS") {
				return false, errors.New("CREATE INDEX CONCURRENTLY in *_notx.sql must include IF NOT EXISTS for idempotency")
			}
			if isDropIndex && !strings.Contains(normalizedStmt, "IF EXISTS") {
				return false, errors.New("DROP INDEX CONCURRENTLY in *_notx.sql must include IF EXISTS for idempotency")
			}
			continue
		}

		return false, errors.New("*_notx.sql must not mix non-CONCURRENTLY SQL statements")
	}

	return true, nil
}

func splitSQLStatements(content string) []string {
	parts := strings.Split(content, ";")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

func stripSQLLineComment(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "--"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// pgAdvisoryLock 获取 PostgreSQL Advisory Lock。
// Advisory Lock 是一种轻量级的锁机制，不与任何特定的数据库对象关联。
// 它非常适合用于应用层面的分布式锁场景，如迁移序列化。
type advisoryLockConnection interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func pgAdvisoryLock(ctx context.Context, db advisoryLockConnection) error {
	ticker := time.NewTicker(migrationsLockRetryInterval)
	defer ticker.Stop()

	for {
		var locked bool
		if err := db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", migrationsAdvisoryLockID).Scan(&locked); err != nil {
			return fmt.Errorf("acquire migrations lock: %w", err)
		}
		if locked {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("acquire migrations lock: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

// pgAdvisoryUnlock 释放 PostgreSQL Advisory Lock。
// 必须在获取锁后确保释放，否则会阻塞其他实例的迁移操作。
func pgAdvisoryUnlock(ctx context.Context, db advisoryLockConnection) error {
	_, err := db.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", migrationsAdvisoryLockID)
	if err != nil {
		return fmt.Errorf("release migrations lock: %w", err)
	}
	return nil
}
