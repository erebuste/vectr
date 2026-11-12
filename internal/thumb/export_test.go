package thumb

// SetBatch sets how many pending rows a backlog pass reads per query.
func SetBatch(q *Queue, n int) { q.batch = n }
