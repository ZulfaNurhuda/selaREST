package domain

import "context"

// VisitReadiness adalah hasil gabungan cuaca, akses faskes, dan saran kunjungan
// sehat untuk satu titik. Bagian yang gagal diambil bernilai nil/kosong dan
// namanya masuk ke Unavailable, bukan menggagalkan seluruh perhitungan: bagian
// yang masih bisa dihitung tetap berguna bagi pengguna.
type VisitReadiness struct {
	Weather       *Weather
	NearestETAMin *int
	Access        MedicalAccess
	RiskFactors   []RiskFactor
	Checklist     []string
	RelatedTopics []TopicFull
	Unavailable   []string
}

// BuildVisitReadiness menggabungkan cuaca, akses faskes, dan rute ke faskes
// terdekat untuk satu titik. extraTopicIDs dan extraChecklist dipakai hanya oleh
// varian personal (/me/visit-readiness), yang menambahkan topik dan butir
// checklist dari progres belajar pengguna di luar yang murni ditentukan oleh
// cuaca dan akses faskes.
func (s *FacilitiesService) BuildVisitReadiness(
	ctx context.Context, lat, lon float64, date, activity string,
	allTopics []TopicFull, extraTopicIDs, extraChecklist []string,
) VisitReadiness {
	var unavailable []string

	w, err := s.weather.Forecast(ctx, lat, lon, date)
	var weatherPtr *Weather
	if err != nil {
		unavailable = append(unavailable, "weather")
	} else {
		weatherPtr = &w
	}

	access, partialFacilities := s.AssessAccess(ctx, lat, lon)
	if partialFacilities {
		unavailable = append(unavailable, "facilities")
	}

	var etaMin *int
	if access.NearestFacility != nil {
		eta, err := s.routing.ETAMinutes(ctx, lat, lon, access.NearestFacility.Lat, access.NearestFacility.Lon)
		if err != nil {
			unavailable = append(unavailable, "routing")
		} else {
			etaMin = &eta
		}
	}

	risks := AssessRisk(w, activity)
	items, _ := s.repo.ListRiskRuleChecklistItems(ctx)
	checklist := BuildChecklist(items, risks, access.Level)
	checklist = append(checklist, extraChecklist...)
	topicIDs := ChecklistTopicIDs(items, risks, access.Level)
	relatedIDs := RelatedTopics(topicIDs, risks, allTopics, extraTopicIDs)

	byID := map[string]TopicFull{}
	for _, t := range allTopics {
		byID[t.ID] = t
	}
	related := make([]TopicFull, 0, len(relatedIDs))
	for _, id := range relatedIDs {
		if t, ok := byID[id]; ok {
			related = append(related, t)
		}
	}

	return VisitReadiness{
		Weather: weatherPtr, NearestETAMin: etaMin, Access: access,
		RiskFactors: risks, Checklist: checklist, RelatedTopics: related, Unavailable: unavailable,
	}
}
