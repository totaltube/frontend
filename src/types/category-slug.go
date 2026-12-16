package types

// TaxonomySlugForLanguage falls back to the legacy slug for older API responses.
func TaxonomySlugForLanguage(slug, base string, languages map[string]string, languageId string) string {
	if value := languages[languageId]; value != "" {
		return value
	}
	if base != "" {
		return base
	}
	return slug
}

func (c CategoryResult) SlugForLanguage(languageId string) string {
	return TaxonomySlugForLanguage(c.Slug, c.BaseSlug, c.LanguageSlugs, languageId)
}

func (c TaxonomyResult) SlugForLanguage(languageId string) string {
	return TaxonomySlugForLanguage(c.Slug, c.BaseSlug, c.LanguageSlugs, languageId)
}

func (c ModelResult) SlugForLanguage(languageId string) string {
	return TaxonomySlugForLanguage(c.Slug, c.BaseSlug, c.LanguageSlugs, languageId)
}

func (c ChannelResult) SlugForLanguage(languageId string) string {
	return TaxonomySlugForLanguage(c.Slug, c.BaseSlug, c.LanguageSlugs, languageId)
}

func (c ChannelShortResult) SlugForLanguage(languageId string) string {
	return TaxonomySlugForLanguage(c.Slug, c.BaseSlug, c.LanguageSlugs, languageId)
}
