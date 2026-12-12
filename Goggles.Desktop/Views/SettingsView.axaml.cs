using Avalonia.Controls;
using Avalonia.Interactivity;
using Avalonia.Platform.Storage;
using Goggles.Desktop.ViewModels;

namespace Goggles.Desktop.Views;

public partial class SettingsView : UserControl
{
    public SettingsView() => InitializeComponent();

    /// <summary>Runners are looked for each time the screen opens; one may have been installed since.</summary>
    protected override void OnAttachedToVisualTree(Avalonia.VisualTreeAttachmentEventArgs e)
    {
        base.OnAttachedToVisualTree(e);
        (DataContext as SettingsViewModel)?.LoadRunners();
    }

    protected override void OnPropertyChanged(Avalonia.AvaloniaPropertyChangedEventArgs change)
    {
        base.OnPropertyChanged(change);
        if (change.Property == IsVisibleProperty && IsVisible)
        {
            (DataContext as SettingsViewModel)?.LoadRunners();
        }
    }

    /// <summary>The folder picker needs the window, so it lives here rather than in the view model.</summary>
    private async void OnChooseLibraryFolder(object? sender, RoutedEventArgs e)
    {
        if (DataContext is not SettingsViewModel settings || TopLevel.GetTopLevel(this)?.StorageProvider is not { } storage)
        {
            return;
        }

        var start = await storage.TryGetFolderFromPathAsync(settings.LibraryRoot);
        var chosen = await storage.OpenFolderPickerAsync(new FolderPickerOpenOptions
        {
            Title = "Choose where games are installed",
            AllowMultiple = false,
            SuggestedStartLocation = start,
        });

        if (chosen.Count > 0 && chosen[0].TryGetLocalPath() is { } path)
        {
            settings.SetLibraryRoot(path);
        }
    }
}
