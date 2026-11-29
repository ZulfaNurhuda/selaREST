-- +goose Up
INSERT INTO checklist_items (id, risk_code, level, text) VALUES
('chk-general', 'GENERAL', 'semua', 'Simpan nomor faskes terdekat'),
('chk-heat-sedang', 'HEAT', 'sedang', 'Bawa air minum dan cairan elektrolit'),
('chk-heat-tinggi', 'HEAT', 'tinggi', 'Hindari aktivitas berat pukul 11.00 sampai 15.00'),
('chk-rain-sedang', 'RAIN', 'sedang', 'Bawa jas hujan dan alas kaki anti slip'),
('chk-rain-tinggi', 'RAIN', 'tinggi', 'Tunda aktivitas di jalur licin atau dekat sungai'),
('chk-altitude-sedang', 'ALTITUDE', 'sedang', 'Naik bertahap dan beri waktu tubuh beradaptasi'),
('chk-altitude-tinggi', 'ALTITUDE', 'tinggi', 'Kenali gejala mabuk ketinggian dan turun bila memburuk'),
('chk-access-terbatas', 'ACCESS', 'terbatas', 'Siapkan obat pribadi dan perlengkapan P3K sendiri');
-- +goose Down
DELETE FROM checklist_items WHERE id IN (
  'chk-general','chk-heat-sedang','chk-heat-tinggi','chk-rain-sedang','chk-rain-tinggi',
  'chk-altitude-sedang','chk-altitude-tinggi','chk-access-terbatas'
);
