-- Keep 239_add_qq_provider_type.sql immutable: it may already have been applied
-- by a preview installation. Reconcile at the current production frontier.
-- Existing QQ-aware constraints are left untouched, avoiding redundant DDL.
DO $$
DECLARE
    target RECORD;
    constraint_expression TEXT;
BEGIN
    FOR target IN
        SELECT * FROM (VALUES
            ('users', 'signup_source', 'users_signup_source_check'),
            ('auth_identities', 'provider_type', 'auth_identities_provider_type_check'),
            ('auth_identity_channels', 'provider_type', 'auth_identity_channels_provider_type_check'),
            ('pending_auth_sessions', 'provider_type', 'pending_auth_sessions_provider_type_check')
        ) AS targets(table_name, column_name, constraint_name)
    LOOP
        SELECT pg_get_expr(conbin, conrelid) INTO constraint_expression
        FROM pg_constraint
        WHERE conrelid = format('%I', target.table_name)::regclass
          AND conname = target.constraint_name AND contype = 'c';

        -- The preceding provider constraints are membership checks. Preserve
        -- their existing providers when adding QQ; do not narrow the set.
        IF constraint_expression IS NOT NULL THEN
            IF position(quote_literal('qq') IN constraint_expression) > 0 THEN
                CONTINUE;
            END IF;
            EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', target.table_name, target.constraint_name);
            constraint_expression := format('(%s) OR %I = %L', constraint_expression, target.column_name, 'qq');
        ELSE
            constraint_expression := format(
                '%I IN (''email'', ''linuxdo'', ''wechat'', ''oidc'', ''github'', ''google'', ''dingtalk'', ''qq'')',
                target.column_name
            );
        END IF;

        EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I CHECK (%s)',
            target.table_name, target.constraint_name, constraint_expression);
    END LOOP;
END;
$$;
