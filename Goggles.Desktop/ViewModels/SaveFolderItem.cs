using CommunityToolkit.Mvvm.Input;
using Goggles.Core.Saves;

namespace Goggles.Desktop.ViewModels;

/// <summary>One save location in the game page's menu.</summary>
public sealed class SaveFolderItem(SaveFolder folder, Action<string> open)
{
    /// <summary>GOG's name for the location, such as "saves".</summary>
    public string Name => folder.Name;

    public string Directory => folder.Directory;

    public IRelayCommand OpenCommand { get; } = new RelayCommand(() => open(folder.Directory));
}
