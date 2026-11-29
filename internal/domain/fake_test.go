package domain

import (
	"context"
	"strings"
)

// fakeWrite menggantikan penyedia AI di dalam uji.
func fakeWrite(_ context.Context, category string, flags []string) (article, error) {
	title := "Contoh materi " + category
	if len(flags) > 0 {
		labels := make([]string, 0, len(flags))
		for _, f := range flags {
			labels = append(labels, flagLabel[f])
		}
		title = "Contoh: " + strings.Join(labels, " dan ")
	}
	return article{
		Title:   title,
		Summary: "Materi tiruan mode uji untuk kategori " + category + ".",
		Body:    strings.Repeat("Ini materi tiruan mode uji yang tidak boleh dipakai sebagai nasihat kesehatan. ", 8),
	}, nil
}
