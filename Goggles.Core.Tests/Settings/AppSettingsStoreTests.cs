using Goggles.Core.Settings;

namespace Goggles.Core.Tests.Settings;

public sealed class AppSettingsStoreTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-settings-").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string FilePath => Path.Combine(_directory, "nested", "settings.json");

    [Fact]
    public void A_missing_file_reads_as_the_defaults()
    {
        var settings = new AppSettingsStore(FilePath).Load();

        Assert.Equal(new AppSettings(), settings);
        Assert.Equal(AppSettings.DefaultLibraryRoot(), settings.EffectiveLibraryRoot);
    }

    [Fact]
    public void Choices_survive_a_restart()
    {
        new AppSettingsStore(FilePath).Save(new AppSettings
        {
            LibraryRoot = "/Volumes/Games",
            SizeUnits = SizeUnits.Decimal,
            Theme = AppTheme.Dark,
            SaveSnapshotsToKeep = 4,
            ShowHiddenGames = true,
        });

        var reloaded = new AppSettingsStore(FilePath).Load();

        Assert.Equal("/Volumes/Games", reloaded.EffectiveLibraryRoot);
        Assert.Equal(SizeUnits.Decimal, reloaded.SizeUnits);
        Assert.Equal(AppTheme.Dark, reloaded.Theme);
        Assert.Equal(4, reloaded.SaveSnapshotsToKeep);
        Assert.True(reloaded.ShowHiddenGames);
    }

    [Fact]
    public void Settings_it_does_not_mention_keep_their_defaults()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
        File.WriteAllText(FilePath, """{"theme": "light"}""");

        var settings = new AppSettingsStore(FilePath).Load();

        Assert.Equal(AppTheme.Light, settings.Theme);
        Assert.Equal(AppSettings.DefaultSnapshotsToKeep, settings.SaveSnapshotsToKeep);
        Assert.Equal(SizeUnits.Binary, settings.SizeUnits);
    }

    [Fact]
    public void A_broken_file_reads_as_the_defaults()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
        File.WriteAllText(FilePath, "{ not json");

        Assert.Equal(new AppSettings(), new AppSettingsStore(FilePath).Load());
    }

    [Fact]
    public void The_snapshot_count_is_kept_within_bounds()
    {
        var store = new AppSettingsStore(FilePath);

        Assert.Equal(1, store.Update(settings => settings with { SaveSnapshotsToKeep = 0 }).SaveSnapshotsToKeep);
        Assert.Equal(100, store.Update(settings => settings with { SaveSnapshotsToKeep = 5000 }).SaveSnapshotsToKeep);
    }

    [Fact]
    public void Saving_tells_whoever_is_listening()
    {
        var store = new AppSettingsStore(FilePath);
        AppSettings? seen = null;
        store.Changed += (_, settings) => seen = settings;

        store.Update(settings => settings with { Theme = AppTheme.Dark });

        Assert.Equal(AppTheme.Dark, seen?.Theme);
    }

    [Fact]
    public void A_blank_library_root_means_the_default()
    {
        Assert.Equal(AppSettings.DefaultLibraryRoot(), new AppSettings { LibraryRoot = "  " }.EffectiveLibraryRoot);
    }
}
