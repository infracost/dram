package ui

import (
	"io"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

// promptIn and promptOut replace the terminal for prompts; tests set them to
// drive huh's accessible mode.
var (
	promptIn  io.Reader
	promptOut io.Writer
)

// Prompt runs one huh field with the brand theme and no help footer.
func Prompt(field huh.Field) error {
	form := huh.NewForm(huh.NewGroup(field)).WithShowHelp(false).WithTheme(brandTheme())
	if promptIn != nil {
		form = form.WithInput(promptIn)
	}
	if promptOut != nil {
		form = form.WithOutput(promptOut)
	}
	return form.Run()
}

// Lipgloss colors for the palette in colors.go, picking the dark or light
// shade from the terminal background.
var (
	brandColor   = lipgloss.AdaptiveColor{Light: hexBrandLight, Dark: hexBrandDark}
	infoColor    = lipgloss.AdaptiveColor{Light: hexInfoLight, Dark: hexInfoDark}
	successColor = lipgloss.AdaptiveColor{Light: hexSuccessLight, Dark: hexSuccessDark}
	failColor    = lipgloss.AdaptiveColor{Light: hexFailLight, Dark: hexFailDark}
	mutedColor   = lipgloss.AdaptiveColor{Light: hexMutedLight, Dark: hexMutedDark}
	textColor    = lipgloss.AdaptiveColor{Light: hexTextLight, Dark: hexTextDark}
	// focusedButtonText is the label color on a focused, brand-filled button.
	// It stays light in both palettes.
	focusedButtonText = lipgloss.AdaptiveColor{Light: hexOnSolid, Dark: hexTextDark}
)

// brandTheme returns a huh theme in the brand palette. Lipgloss drops the
// colors when color is off.
func brandTheme() *huh.Theme {
	t := huh.ThemeBase()

	t.Focused.Base = t.Focused.Base.BorderForeground(brandColor)
	t.Focused.Title = t.Focused.Title.Foreground(brandColor).Bold(true)
	t.Focused.NoteTitle = t.Focused.NoteTitle.Foreground(brandColor).Bold(true).MarginBottom(1)
	t.Focused.Directory = t.Focused.Directory.Foreground(brandColor)
	t.Focused.Description = t.Focused.Description.Foreground(mutedColor)
	t.Focused.ErrorIndicator = t.Focused.ErrorIndicator.Foreground(failColor)
	t.Focused.ErrorMessage = t.Focused.ErrorMessage.Foreground(failColor)
	t.Focused.SelectSelector = t.Focused.SelectSelector.Foreground(brandColor)
	t.Focused.NextIndicator = t.Focused.NextIndicator.Foreground(infoColor)
	t.Focused.PrevIndicator = t.Focused.PrevIndicator.Foreground(infoColor)
	t.Focused.MultiSelectSelector = t.Focused.MultiSelectSelector.Foreground(brandColor)
	t.Focused.Option = t.Focused.Option.Foreground(textColor)
	t.Focused.UnselectedOption = t.Focused.UnselectedOption.Foreground(textColor)
	t.Focused.SelectedOption = t.Focused.SelectedOption.Foreground(successColor)
	t.Focused.SelectedPrefix = lipgloss.NewStyle().Foreground(successColor).SetString(GlyphPass + " ")
	t.Focused.UnselectedPrefix = lipgloss.NewStyle().Foreground(mutedColor).SetString(GlyphBullet + " ")
	t.Focused.FocusedButton = t.Focused.FocusedButton.Foreground(focusedButtonText).Background(brandColor)
	t.Focused.Next = t.Focused.FocusedButton
	t.Focused.BlurredButton = t.Focused.BlurredButton.Foreground(mutedColor)
	t.Focused.TextInput.Cursor = t.Focused.TextInput.Cursor.Foreground(infoColor)
	t.Focused.TextInput.Prompt = t.Focused.TextInput.Prompt.Foreground(brandColor)
	t.Focused.TextInput.Placeholder = t.Focused.TextInput.Placeholder.Foreground(mutedColor)

	t.Blurred = t.Focused
	t.Blurred.Base = t.Focused.Base.BorderStyle(lipgloss.HiddenBorder())
	t.Blurred.NextIndicator = lipgloss.NewStyle()
	t.Blurred.PrevIndicator = lipgloss.NewStyle()

	t.Group.Title = t.Focused.Title
	t.Group.Description = t.Focused.Description

	return t
}
