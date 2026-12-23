package photos

import (
	"context"
	"fmt"
)

// Verify a newly selected directory against existing picks and up to three
// representative files. Never read the previous location during relocation.
func verifyFile(ctx context.Context, dir string, f *entry, old *indexed) error {
	if f.size != old.size {
		return fmt.Errorf("原片 %s 大小不同，未更改原关联", f.path)
	}
	digest := old.digest
	if digest == "" {
		digest = old.anchor
	}
	if digest == "" {
		return nil
	}
	hash, err := f.source(dir).digest(ctx)
	if err != nil {
		return fmt.Errorf("无法核对 %s，未更改原关联。%w", f.path, err)
	}
	if hash != digest {
		return fmt.Errorf("%s 内容和原记录不同，未更改原关联", f.path)
	}
	f.hash = hash
	return nil
}

// Sample only the first, middle and final files. Reuse unchanged hashes on
// routine rescans, but never trust them in place of reading a relocated file.
func anchors(ctx context.Context, dir string, files []entry) map[string]string {
	result := map[string]string{}
	if len(files) == 0 {
		return result
	}
	for _, idx := range []int{0, len(files) / 2, len(files) - 1} {
		f := &files[idx]
		if _, ok := result[f.id]; ok {
			continue
		}
		hash := f.hash
		if hash == "" && f.unchanged() && !f.old.missing {
			hash = f.old.anchor
			if hash == "" {
				hash = f.old.digest
			}
		}
		if hash == "" {
			hash, _ = f.source(dir).digest(ctx)
		}
		if hash != "" {
			result[f.id] = hash
		}
	}
	return result
}
