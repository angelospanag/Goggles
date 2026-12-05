using Avalonia.Media.Imaging;
using CommunityToolkit.Mvvm.ComponentModel;
using Goggles.Core.Api.Catalog.Models;

namespace Goggles.Desktop.ViewModels;

/// <summary>One screenshot in the detail page's carousel. The thumbnail arrives after the item is shown.</summary>
public sealed partial class ScreenshotItem(Screenshot screenshot) : ObservableObject
{
    public Screenshot Screenshot { get; } = screenshot;

    [ObservableProperty]
    public partial Bitmap? Thumbnail { get; set; }
}

/// <summary>"Minimum" or "Recommended", with the rows GOG lists under it.</summary>
public sealed record RequirementGroup(string Title, IReadOnlyList<Requirement> Items);
