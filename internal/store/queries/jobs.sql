-- name: CountJobs :many
-- CountJobs counts the unfinished and given-up jobs of the queue by kind and by the state the metrics report: a job
-- that waits for a worker or for its time is queued, and one whose last attempt failed is failed, whether it will be
-- tried again or not. Completed and cancelled jobs are finished and not counted.
SELECT kind,
    (CASE state
        WHEN 'running' THEN 'running'
        WHEN 'available' THEN 'queued'
        WHEN 'scheduled' THEN 'queued'
        ELSE 'failed'
    END)::text AS job_state,
    count(*) AS jobs
FROM river_job
WHERE state IN ('available', 'scheduled', 'running', 'retryable', 'discarded')
GROUP BY kind, job_state;
