#!/bin/sh
set -eu
result=$(docker compose exec -T db psql -XAt -v ON_ERROR_STOP=1 -U meddevice -d meddevice <<'SQL'
SELECT
    EXISTS (SELECT 1 FROM audit_events WHERE actor = 'viewer' AND action = 'command' AND outcome = 'denied')
    AND EXISTS (SELECT 1 FROM audit_events WHERE actor = 'viewer' AND action = 'login' AND outcome = 'denied')
    AND EXISTS (
        SELECT 1 FROM audit_events request
        JOIN audit_events result USING (operation_id, actor, action)
        WHERE request.actor = 'operator' AND request.action = 'RESET'
          AND request.outcome = 'requested' AND result.outcome = 'applied'
    )
    AND EXISTS (SELECT 1 FROM audit_events WHERE actor = 'operator' AND action = 'START' AND outcome = 'rejected');
SQL
)
test "$result" = t
printf '%s\n' 'Verified persisted login, authorization and command audit events.'
