-- A completed run also records empty days so other workers can skip them.
CREATE TABLE profit_reconciliation_runs (
    day date PRIMARY KEY,
    computed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE profit_reconciliation_days (
    day date NOT NULL REFERENCES profit_reconciliation_runs(day) ON DELETE CASCADE,
    dimension text NOT NULL CHECK (dimension IN ('group','wallet','price')),
    dimension_key text NOT NULL,
    result jsonb NOT NULL,
    PRIMARY KEY (day, dimension, dimension_key)
);
