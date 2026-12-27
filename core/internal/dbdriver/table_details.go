package dbdriver

import "context"

type ForeignKeyInfo struct {
	Name         string `json:"name"`
	Column       string `json:"column"`
	TargetSchema string `json:"targetSchema"`
	TargetTable  string `json:"targetTable"`
	TargetColumn string `json:"targetColumn"`
}

type TriggerInfo struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
}

type TableDetails struct {
	ForeignKeys []ForeignKeyInfo `json:"foreignKeys"`
	Triggers    []TriggerInfo    `json:"triggers"`
}

type TableDetailsProvider interface {
	TableDetails(ctx context.Context, database, schema, table string) (TableDetails, error)
}

type detailRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func readForeignKeys(rows detailRows) ([]ForeignKeyInfo, error) {
	out := make([]ForeignKeyInfo, 0)
	for rows.Next() {
		var key ForeignKeyInfo
		if err := rows.Scan(&key.Name, &key.Column, &key.TargetSchema, &key.TargetTable, &key.TargetColumn); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

func readTriggers(rows detailRows) ([]TriggerInfo, error) {
	out := make([]TriggerInfo, 0)
	for rows.Next() {
		var trigger TriggerInfo
		if err := rows.Scan(&trigger.Name, &trigger.Definition); err != nil {
			return nil, err
		}
		out = append(out, trigger)
	}
	return out, rows.Err()
}

func (d *mysqlDriver) TableDetails(ctx context.Context, database, _ string, table string) (TableDetails, error) {
	var out TableDetails
	keys, err := d.db.QueryContext(ctx, `
		SELECT CONSTRAINT_NAME, COLUMN_NAME, REFERENCED_TABLE_SCHEMA, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME
		FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY CONSTRAINT_NAME, ORDINAL_POSITION`, database, table)
	if err != nil {
		return out, err
	}
	defer func() { _ = keys.Close() }()
	out.ForeignKeys, err = readForeignKeys(keys)
	if err != nil {
		return out, err
	}
	triggers, err := d.db.QueryContext(ctx, `
		SELECT TRIGGER_NAME, CONCAT_WS(' ', ACTION_TIMING, EVENT_MANIPULATION, 'FOR EACH ROW', ACTION_STATEMENT)
		FROM information_schema.TRIGGERS
		WHERE EVENT_OBJECT_SCHEMA = ? AND EVENT_OBJECT_TABLE = ?
		ORDER BY TRIGGER_NAME`, database, table)
	if err != nil {
		return out, err
	}
	defer func() { _ = triggers.Close() }()
	out.Triggers, err = readTriggers(triggers)
	return out, err
}

func (d *pgDriver) TableDetails(ctx context.Context, database, schema, table string) (TableDetails, error) {
	var out TableDetails
	pool, err := d.poolFor(ctx, database)
	if err != nil {
		return out, err
	}
	schema = schemaOrDefault(schema)
	keys, err := pool.Query(ctx, `
		SELECT c.conname, source_col.attname, target_ns.nspname, target.relname, target_col.attname
		FROM pg_catalog.pg_constraint c
		JOIN pg_catalog.pg_class source ON source.oid = c.conrelid
		JOIN pg_catalog.pg_namespace source_ns ON source_ns.oid = source.relnamespace
		JOIN pg_catalog.pg_class target ON target.oid = c.confrelid
		JOIN pg_catalog.pg_namespace target_ns ON target_ns.oid = target.relnamespace
		JOIN LATERAL unnest(c.conkey, c.confkey) WITH ORDINALITY AS cols(src, dst, position) ON true
		JOIN pg_catalog.pg_attribute source_col ON source_col.attrelid = source.oid AND source_col.attnum = cols.src
		JOIN pg_catalog.pg_attribute target_col ON target_col.attrelid = target.oid AND target_col.attnum = cols.dst
		WHERE c.contype = 'f' AND source_ns.nspname = $1 AND source.relname = $2
		ORDER BY c.conname, cols.position`, schema, table)
	if err != nil {
		return out, err
	}
	defer keys.Close()
	out.ForeignKeys, err = readForeignKeys(keys)
	if err != nil {
		return out, err
	}
	triggers, err := pool.Query(ctx, `
		SELECT t.tgname, pg_catalog.pg_get_triggerdef(t.oid, true)
		FROM pg_catalog.pg_trigger t
		JOIN pg_catalog.pg_class tab ON tab.oid = t.tgrelid
		JOIN pg_catalog.pg_namespace ns ON ns.oid = tab.relnamespace
		WHERE NOT t.tgisinternal AND ns.nspname = $1 AND tab.relname = $2
		ORDER BY t.tgname`, schema, table)
	if err != nil {
		return out, err
	}
	defer triggers.Close()
	out.Triggers, err = readTriggers(triggers)
	return out, err
}
