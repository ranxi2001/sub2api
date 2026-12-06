package repository

// These expressions are shared by report grouping AND exact list filters.
// Read only top-level error metadata, never bodies or earlier attempt arrays.
func opsReportReasonSQL(alias string) string {
	return "COALESCE(NULLIF(" + alias + ".upstream_error_message,''), " + alias + ".error_message, '')"
}

func opsReportCodeSQL(alias string) string {
	return "COALESCE(NULLIF(" + alias + ".report_metadata->>'code',''), NULLIF(" + alias + ".provider_error_code,''), " + opsEffectiveTypeSQL(alias) + ", '')"
}

func opsReportCodeSourceSQL(alias string) string {
	return "CASE WHEN COALESCE(NULLIF(" + alias + ".report_metadata->>'code',''),NULLIF(" + alias + ".provider_error_code,'')) IS NULL THEN 'record_type' ELSE 'reported_code' END"
}

func opsReportClientStatusSQL(alias string) string {
	p := alias + "."
	return `(CASE WHEN ` + p + `report_metadata->>'wire_status' ~ '^[1-5][0-9]{2}$' THEN (` + p + `report_metadata->>'wire_status')::int
 WHEN NOT ` + p + `stream THEN NULLIF(` + p + `status_code,0) ELSE NULL END)`
}

func opsReportClassSQL(alias string) string {
	p := alias + "."
	return `(CASE WHEN ` + p + `error_type='client_canceled' THEN 'canceled'
	WHEN COALESCE(` + p + `status_code,0)<400 AND ` + p + `error_type NOT IN ('transport_error','cyber_policy') AND COALESCE(` + p + `report_metadata->>'stream_error','false')<>'true' THEN 'unknown'
 WHEN ` + opsEffectiveOwnerSQL(alias) + `='client' OR ` + opsEffectivePhaseSQL(alias) + ` IN ('request','auth') THEN 'request'
 WHEN ` + p + `report_metadata->>'stream_error'='true' OR (` + p + `stream AND ` + p + `error_type='cyber_policy') THEN 'stream_error'
 WHEN ` + opsEffectivePhaseSQL(alias) + ` IN ('upstream','account_auth','network') THEN 'provider'
 ELSE 'platform' END)`
}

func opsReportKeySQL(alias string) string {
	p := alias + "."
	return `md5(jsonb_build_array(` + p + `account_id, ` + p + `group_id, COALESCE(` + p + `platform,''),
 COALESCE(NULLIF(` + p + `requested_model,''),NULLIF(` + p + `model,''),''), ` + opsReportClientStatusSQL(alias) + `, NULLIF(` + p + `status_code,0), NULLIF(` + p + `upstream_status_code,0),
 ` + opsReportCodeSQL(alias) + `, ` + opsReportCodeSourceSQL(alias) + `, ` + opsReportReasonSQL(alias) + `, ` + opsReportClassSQL(alias) + `)::text)`
}
