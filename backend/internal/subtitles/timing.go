package subtitles

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var nonDialogue = regexp.MustCompile(`<[^>]*>|\{[^}]*\}|\[[^\]]*\]|\([^)]*\)|[♪♫]`)

func dialogueLength(text string) int {
	return utf8.RuneCountInString(strings.TrimSpace(nonDialogue.ReplaceAllString(text, "")))
}

type timingSamples struct {
	indices []int
	starts  []time.Duration
}

// Use the same dialogue samples for every method, so dense scenes don't dominate.
func sampleTiming(source, reference []Cue) timingSamples {
	var samples timingSamples
	for _, cue := range reference {
		if dialogueLength(cue.Text) > 1 {
			samples.starts = append(samples.starts, cue.Start)
		}
	}
	slices.Sort(samples.starts)
	const bucket = 14 * time.Second
	longest := 0
	for i, cue := range source {
		length := dialogueLength(cue.Text)
		if length < 16 {
			continue
		}
		last := len(samples.indices) - 1
		if last < 0 || source[samples.indices[last]].Start/bucket != cue.Start/bucket {
			samples.indices = append(samples.indices, i)
			longest = length
		} else if length > longest {
			samples.indices[last] = i
			longest = length
		}
	}
	return samples
}

type timingScore struct {
	loss   time.Duration
	hits   int
	errors []time.Duration
}

func (s timingScore) reliable() bool {
	return s.hits*5 >= len(s.errors)*3
}

func (s timingSamples) score(cues []Cue) timingScore {
	var score timingScore
	for _, i := range s.indices {
		start := cues[i].Start
		j, _ := slices.BinarySearch(s.starts, start)
		if j == len(s.starts) || j > 0 && start-s.starts[j-1] < s.starts[j]-start {
			j--
		}
		delta := s.starts[j] - start
		score.errors = append(score.errors, delta)
		score.loss += min(delta.Abs(), 2*time.Second)
		if delta.Abs() <= time.Second {
			score.hits++
		}
	}
	score.loss /= time.Duration(len(s.indices))
	return score
}

// Interpolate small corrections only where nearby dialogue agrees on the residual drift.
func (s timingSamples) refine(cues []Cue, errors []time.Duration) []Cue {
	const step = 90 * time.Second
	const radius = 135 * time.Second
	shifts := make([]time.Duration, cues[len(cues)-1].Start/step+2)
	var window []time.Duration
	left := 0
	for i := range shifts {
		center := time.Duration(i) * step
		for left < len(s.indices) && cues[s.indices[left]].Start < center-radius {
			left++
		}
		window = window[:0]
		for j := left; j < len(s.indices) && cues[s.indices[j]].Start <= center+radius; j++ {
			window = append(window, errors[j])
		}
		if len(window) < 6 {
			continue
		}
		slices.Sort(window)
		median := (window[(len(window)-1)/2] + window[len(window)/2]) / 2
		if median.Abs() < 100*time.Millisecond || median.Abs() > 1200*time.Millisecond {
			continue
		}
		votes := 0
		for _, delta := range window {
			if (delta - median).Abs() <= 650*time.Millisecond {
				votes++
			}
		}
		if votes*5 >= len(window)*3 {
			shifts[i] = median
		}
	}
	out := slices.Clone(cues)
	for i, cue := range cues {
		j := cue.Start / step
		fraction := float64(cue.Start%step) / float64(step)
		shift := shifts[j] + scaleDuration(shifts[j+1]-shifts[j], fraction)
		out[i].Start += shift
		out[i].End += shift
	}
	return out
}
