-- Each pass of a scheduled background job; the service keeps the newest runs per job.
CREATE TABLE operations_job_runs (
    id integer PRIMARY KEY,
    job text NOT NULL,
    trigger text NOT NULL,
    started_at timestamp NOT NULL,
    duration_ms integer NOT NULL,
    error text NOT NULL DEFAULT ''
);

CREATE INDEX operations_job_runs_job_idx ON operations_job_runs (job, id DESC);
