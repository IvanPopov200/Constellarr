CREATE TABLE onboarding (
    id boolean PRIMARY KEY CHECK (id),
    step text NOT NULL,
    methods text[] NOT NULL DEFAULT '{}'
);

-- Administrators upgrading an existing installation can reopen the guide explicitly.
INSERT INTO onboarding (id, step)
SELECT true, CASE WHEN EXISTS (SELECT 1 FROM auth_users) THEN 'complete' ELSE '' END;
