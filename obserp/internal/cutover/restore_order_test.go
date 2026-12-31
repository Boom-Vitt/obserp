package cutover

import (
	"strings"
	"testing"
)

func TestOrderPartitionConstraints(t *testing.T) {
	toc := strings.NewReplacer(
		"|", "; 2606 10 ",
		">", ";\tdepends on: ",
	).Replace(`1|TABLE private root owner
2|TABLE private branch owner
3|TABLE private leaf owner
4|CONSTRAINT private root root_pkey owner
>1
5|CONSTRAINT private branch branch_pkey owner
>2 4
6|CONSTRAINT private leaf leaf_pkey owner
>3 5
7|CONSTRAINT private leaf unrelated owner
>3
8|INDEX ATTACH private branch_pkey owner
>4 2 5
9|INDEX ATTACH private leaf_pkey owner
>5 3 6
`)
	var ids []string
	for line := range strings.Lines(string(orderPartitionConstraints([]byte(toc)))) {
		id, _, _ := strings.Cut(line, ";")
		ids = append(ids, id)
	}
	if got := strings.Join(ids, " "); got != "1 2 3 6 5 4 7 8 9" {
		t.Fatalf("archive entries in order %q", got)
	}
	if got := orderPartitionConstraints([]byte("1; 2606 10 CONSTRAINT public probe probe_pkey owner\n")); got != nil {
		t.Fatalf("unexpected reorder of a regular constraint: %s", got)
	}
}
