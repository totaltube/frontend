package handlers

import (
	"context"
	"net/http"
	"testing"

	"sersh.com/totaltube/frontend/types"
)

func TestBuildCountInfoFromRequestNormalizesValues(t *testing.T) {
	config := types.NewConfig()
	config.Routes.IdXorKey = 7

	encodedCategoryId := int64(10) ^ config.Routes.IdXorKey
	encodedContentId := int64(42) ^ config.Routes.IdXorKey
	req, err := http.NewRequest("GET", "/c?t=c&cid=13&id=45&tid=40000&pos=3&cv=false", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.URL.RawQuery = "t=" + config.Params.CountTypeCategory +
		"&cid=" + "13" +
		"&id=" + "45" +
		"&tid=40000&pos=3&cv=false"

	ctx := context.WithValue(req.Context(), types.ContextKeyConfig, config)
	ctx = context.WithValue(ctx, types.ContextKeyHostName, "example.com")
	ctx = context.WithValue(ctx, types.ContextKeyIp, "1.2.3.4")
	req = req.WithContext(ctx)

	info, ok := buildCountInfoFromRequest(req)
	if !ok {
		t.Fatal("expected count info")
	}
	if info.categoryId != encodedCategoryId^config.Routes.IdXorKey {
		t.Fatalf("expected decoded category id %d, got %d", encodedCategoryId^config.Routes.IdXorKey, info.categoryId)
	}
	if info.contentId != encodedContentId^config.Routes.IdXorKey {
		t.Fatalf("expected decoded content id %d, got %d", encodedContentId^config.Routes.IdXorKey, info.contentId)
	}
	if info.countType != types.CountTypeCategory {
		t.Fatalf("expected category count type, got %v", info.countType)
	}
	if info.countThumbId != maxCountThumbId {
		t.Fatalf("expected thumb id clamp to %d, got %d", maxCountThumbId, info.countThumbId)
	}
	if info.countPosition != 3 {
		t.Fatalf("expected position 3, got %d", info.countPosition)
	}
	if info.countView {
		t.Fatal("expected countView=false")
	}
}

func TestBuildCountInfoFromRotationNormalizesValues(t *testing.T) {
	config := types.NewConfig()
	config.Routes.IdXorKey = 11
	encodedCategoryId := int64(20) ^ config.Routes.IdXorKey
	encodedContentId := int64(50) ^ config.Routes.IdXorKey

	info, ok := buildCountInfoFromRotation(rotationParams{
		Type:       types.CountTypeCategory,
		CategoryId: encodedCategoryId,
		ContentId:  encodedContentId,
		ThumbId:    -40000,
		Position:   -5,
	}, config, "example.com", "1.2.3.4", "Mozilla/5.0")
	if !ok {
		t.Fatal("expected count info")
	}
	if info.categoryId != 20 {
		t.Fatalf("expected decoded category id 20, got %d", info.categoryId)
	}
	if info.contentId != 50 {
		t.Fatalf("expected decoded content id 50, got %d", info.contentId)
	}
	if info.countThumbId != minCountThumbId {
		t.Fatalf("expected thumb id clamp to %d, got %d", minCountThumbId, info.countThumbId)
	}
	if info.countPosition != -1 {
		t.Fatalf("expected normalized position -1, got %d", info.countPosition)
	}
	if !info.countView {
		t.Fatal("expected countView=true")
	}
}

func TestNormalizeCountInfoRejectsInvalidTargets(t *testing.T) {
	config := types.NewConfig()
	tests := []struct {
		name       string
		countType  types.CountType
		categoryId int64
		contentId  int64
	}{
		{name: "none", countType: types.CountTypeNone, categoryId: 1, contentId: 1},
		{name: "top content without content", countType: types.CountTypeTopContent, categoryId: 1},
		{name: "top categories without category", countType: types.CountTypeTopCategories, contentId: 1},
		{name: "category view without category", countType: types.CountTypeCategoryView, contentId: 1},
		{name: "category without content", countType: types.CountTypeCategory, categoryId: 1},
		{name: "category without category", countType: types.CountTypeCategory, contentId: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := normalizeCountInfo(config, "example.com", "1.2.3.4", tt.categoryId, tt.contentId, true, tt.countType, -1, -1); ok {
				t.Fatal("expected invalid target to be rejected")
			}
		})
	}
}
