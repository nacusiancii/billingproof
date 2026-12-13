package engine

import "context"

// DDMinResult holds the output of Zeller's (1999) Delta Debugging algorithm.
type DDMinResult[T any] struct {
	OriginalLength int
	MinimalLength  int
	Evaluations    int
	MinimalTrace   []T
}

// DDMin finds a 1-minimal failing subsequence of trace within maxEvaluations.
func DDMin[T any](
	ctx context.Context,
	trace []T,
	stillFails func(ctx context.Context, candidate []T) (bool, error),
	maxEvaluations int,
) (DDMinResult[T], error) {
	if maxEvaluations <= 0 {
		maxEvaluations = 48
	}
	current := make([]T, len(trace))
	copy(current, trace)

	if len(current) <= 1 {
		return DDMinResult[T]{
			OriginalLength: len(trace),
			MinimalLength:  len(current),
			Evaluations:    0,
			MinimalTrace:   current,
		}, nil
	}

	n := 2
	evaluations := 0

	for len(current) >= 2 && evaluations < maxEvaluations {
		if err := ctx.Err(); err != nil {
			return DDMinResult[T]{}, err
		}

		chunkSize := (len(current) + n - 1) / n
		reduced := false

		// 1. Try individual chunks first (fast coarse shrink)
		for i := 0; i < len(current) && evaluations < maxEvaluations; i += chunkSize {
			end := i + chunkSize
			if end > len(current) {
				end = len(current)
			}
			subset := current[i:end]
			if len(subset) == 0 || len(subset) == len(current) {
				continue
			}
			evaluations++
			fails, err := stillFails(ctx, subset)
			if err != nil {
				return DDMinResult[T]{}, err
			}
			if fails {
				next := make([]T, len(subset))
				copy(next, subset)
				current = next
				n = 2
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		// 2. Try complements (removing one chunk at a time)
		for i := 0; i < len(current) && evaluations < maxEvaluations; i += chunkSize {
			end := i + chunkSize
			if end > len(current) {
				end = len(current)
			}
			complement := make([]T, 0, len(current)-(end-i))
			complement = append(complement, current[:i]...)
			complement = append(complement, current[end:]...)
			if len(complement) == 0 || len(complement) == len(current) {
				continue
			}
			evaluations++
			fails, err := stillFails(ctx, complement)
			if err != nil {
				return DDMinResult[T]{}, err
			}
			if fails {
				current = complement
				if n > 2 {
					n--
				} else {
					n = 2
				}
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}

		// 3. Increase granularity until 1-minimal
		if n >= len(current) {
			break
		}
		n *= 2
		if n > len(current) {
			n = len(current)
		}
	}

	return DDMinResult[T]{
		OriginalLength: len(trace),
		MinimalLength:  len(current),
		Evaluations:    evaluations,
		MinimalTrace:   current,
	}, nil
}
