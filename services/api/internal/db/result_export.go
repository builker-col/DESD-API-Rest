package db

import "database/sql"

type resultExportRow interface {
	Scan(...any) error
}

func scanResultPageExport(row resultExportRow) (ResultPageExport, error) {
	var out ResultPageExport
	var filePath sql.NullString
	var confRot, confInc, confCorte, confLeg, confBlanco, tiempo sql.NullFloat64
	if err := row.Scan(
		&out.ResultFileID, &out.TaskID, &out.Filename, &filePath, &out.Pagina,
		&out.EsRotado, &confRot,
		&out.EsInclinado, &confInc,
		&out.TieneCorte, &confCorte,
		&out.EsIlegible, &confLeg,
		&out.EsBlanco, &out.EsBlancoDudoso, &confBlanco,
		&out.Fallo, &tiempo,
	); err != nil {
		return out, err
	}
	out.FilePath = filePath.String
	out.ConfRotacion = nullFloatPtr(confRot)
	out.ConfInclinacion = nullFloatPtr(confInc)
	out.ConfCorte = nullFloatPtr(confCorte)
	out.ConfLegibilidad = nullFloatPtr(confLeg)
	out.ConfBlanco = nullFloatPtr(confBlanco)
	out.TiempoInferencia = nullFloatPtr(tiempo)
	return out, nil
}

func scanResultDuplicateExport(row resultExportRow) (ResultDuplicateExport, error) {
	var out ResultDuplicateExport
	var filePath sql.NullString
	var p1, p2 sql.NullInt64
	var sim sql.NullFloat64
	if err := row.Scan(&out.TaskID, &out.Filename, &filePath, &p1, &p2, &sim); err != nil {
		return out, err
	}
	out.FilePath = filePath.String
	if p1.Valid {
		v := int(p1.Int64)
		out.Pagina1 = &v
	}
	if p2.Valid {
		v := int(p2.Int64)
		out.Pagina2 = &v
	}
	out.Similitud = nullFloatPtr(sim)
	return out, nil
}

func nullFloatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
