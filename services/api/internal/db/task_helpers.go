package db

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

func allocateTaskID(ctx context.Context, requested string, taskExists func(context.Context, string) (bool, error)) (string, error) {
	candidate := strings.TrimSpace(requested)
	if candidate == "" {
		candidate = fmt.Sprintf("task_%s_%04d", time.Now().Format("20060102_150405"), rand.Intn(10000))
	}
	exists, err := taskExists(ctx, candidate)
	if err != nil || !exists {
		return candidate, err
	}
	base := candidate
	for i := 0; i < 20; i++ {
		candidate = fmt.Sprintf("%s_%s_%03d", base, time.Now().Format("150405"), rand.Intn(1000))
		exists, err = taskExists(ctx, candidate)
		if err != nil || !exists {
			return candidate, err
		}
	}
	return fmt.Sprintf("%s_%d", base, time.Now().UnixNano()), nil
}

func canAccessOwner(ctx context.Context, viewer *User, ownerUserID int, isAssigned func(context.Context, int, int) (bool, error)) (bool, error) {
	if viewer == nil {
		return false, nil
	}
	if viewer.IsRoleAdmin() {
		return true, nil
	}
	if viewer.ID == ownerUserID {
		return true, nil
	}
	if viewer.IsRoleEncargado() {
		return isAssigned(ctx, viewer.ID, ownerUserID)
	}
	return false, nil
}

func scanTask(row interface{ Scan(...any) error }) (Result, error) {
	var r Result
	var username *string
	var rsID, rsResultID, rsItemsProc *int
	var rsStatus *string
	var rsTotalFiles, rsTotalFilesProc, rsItemsExp *int
	var rsModels, rsCurrFile *string
	var rsLastUpd *time.Time
	var rsSample, rsTotalPages *int

	if err := row.Scan(
		&r.ID, &r.CollectionID, &r.UserID, &username, &r.CreatedAt, &r.UpdatedAt,
		&rsID, &rsResultID, &rsStatus, &rsTotalFiles, &rsTotalFilesProc,
		&rsItemsExp, &rsItemsProc, &rsModels, &rsCurrFile, &rsLastUpd,
		&rsSample, &rsTotalPages,
	); err != nil {
		return Result{}, err
	}
	if username != nil {
		r.Username = *username
	}
	if rsID != nil && rsStatus != nil {
		st := &ResultStatus{
			ID:                  *rsID,
			ResultID:            *rsResultID,
			Status:              *rsStatus,
			TotalFiles:          rsTotalFiles,
			TotalFilesProcessed: rsTotalFilesProc,
			TotalItemsExpected:  rsItemsExp,
			Models:              rsModels,
			CurrentFile:         rsCurrFile,
			SamplePercent:       rsSample,
			TotalPages:          rsTotalPages,
		}
		if rsItemsProc != nil {
			st.TotalItemsProcessed = *rsItemsProc
		}
		if rsLastUpd != nil {
			st.LastUpdated = *rsLastUpd
		}
		r.Status = st
	}
	return r, nil
}

func scanFileReportRows(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]FileReportRow, error) {
	out := make([]FileReportRow, 0)
	for rows.Next() {
		var r FileReportRow
		if err := rows.Scan(
			&r.UserID, &r.Username, &r.UserRole, &r.TaskID,
			&r.Filename, &r.FilePath, &r.Source, &r.Models, &r.Status,
			&r.Pages, &r.SizeBytes, &r.AlertsCount, &r.ProcessedAt,
			&r.SamplePercent, &r.TotalPages,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
