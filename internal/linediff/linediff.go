// Package linediff compares two texts line by line.
package linediff

// Edit is one step from a to b: "-" takes line A of a away, "+" adds line B
// of b, " " keeps both.
type Edit struct {
	Op   byte
	A, B int // index into a and b, -1 where there is none
}

// maxCells bounds the work: past it a change is shown as replaced, whole.
const maxCells = 1_000_000

// Edits lists the operations turning a into b.
func Edits(a, b []string) []Edit {
	n, m := len(a), len(b)
	out := make([]Edit, 0, n+m)
	pre := 0
	for pre < n && pre < m && a[pre] == b[pre] {
		out = append(out, Edit{' ', pre, pre})
		pre++
	}
	suf := 0
	for suf < n-pre && suf < m-pre && a[n-1-suf] == b[m-1-suf] {
		suf++
	}
	x, y := a[pre:n-suf], b[pre:m-suf]
	if len(x)*len(y) > maxCells {
		for i := range x {
			out = append(out, Edit{'-', pre + i, -1})
		}
		for j := range y {
			out = append(out, Edit{'+', -1, pre + j})
		}
	} else {
		w := len(y) + 1
		t := make([]uint32, (len(x)+1)*w)
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else {
					t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(x) || j < len(y) {
			switch {
			case i < len(x) && j < len(y) && x[i] == y[j]:
				out = append(out, Edit{' ', pre + i, pre + j})
				i, j = i+1, j+1
			case j == len(y) || (i < len(x) && t[(i+1)*w+j] >= t[i*w+j+1]):
				out = append(out, Edit{'-', pre + i, -1})
				i++
			default:
				out = append(out, Edit{'+', -1, pre + j})
				j++
			}
		}
	}
	for k := range suf {
		out = append(out, Edit{' ', n - suf + k, m - suf + k})
	}
	return out
}
