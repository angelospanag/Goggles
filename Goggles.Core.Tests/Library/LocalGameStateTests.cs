using Goggles.Core.Library;

namespace Goggles.Core.Tests.Library;

public class LocalGameStateTests : IDisposable
{
    private readonly string _directory = Directory.CreateTempSubdirectory("goggles-state-").FullName;

    public void Dispose() => Directory.Delete(_directory, recursive: true);

    private string FilePath => Path.Combine(_directory, "nested", "games.json");

    [Fact]
    public void Favourites_survive_a_restart()
    {
        var state = new LocalGameState(FilePath);
        state.SetFavorite(1, true);
        state.SetFavorite(2, true);
        state.SetFavorite(1, false);

        var reopened = new LocalGameState(FilePath);

        Assert.False(reopened.IsFavorite(1));
        Assert.True(reopened.IsFavorite(2));
        Assert.Equal([2L], reopened.Favorites());
    }

    [Fact]
    public void Records_when_a_game_was_last_started()
    {
        var time = new FakeTimeProvider(new DateTimeOffset(2026, 12, 5, 10, 0, 0, TimeSpan.Zero));
        new LocalGameState(FilePath, time).RecordPlayed(7);

        var reopened = new LocalGameState(FilePath);

        Assert.Equal(time.GetUtcNow(), reopened.LastPlayed(7));
        Assert.Null(reopened.LastPlayed(8));
    }

    [Fact]
    public void Every_last_played_time_comes_back_in_one_read()
    {
        var time = new FakeTimeProvider(new DateTimeOffset(2026, 12, 5, 10, 0, 0, TimeSpan.Zero));
        var state = new LocalGameState(FilePath, time);
        state.RecordPlayed(7);
        time.Advance(TimeSpan.FromHours(1));
        state.RecordPlayed(9);

        var all = new LocalGameState(FilePath).AllLastPlayed();

        Assert.Equal(2, all.Count);
        Assert.True(all[9] > all[7]);
    }

    [Fact]
    public void A_corrupt_file_is_treated_as_empty()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(FilePath)!);
        File.WriteAllText(FilePath, "{ not json");

        var state = new LocalGameState(FilePath);

        Assert.False(state.IsFavorite(1));
        state.SetFavorite(1, true);
        Assert.True(new LocalGameState(FilePath).IsFavorite(1));
    }

    [Fact]
    public void Games_follow_gog_until_the_user_hides_or_shows_one()
    {
        var state = new LocalGameState(FilePath);

        Assert.False(state.IsHidden(1, hiddenOnGog: false));
        Assert.True(state.IsHidden(2, hiddenOnGog: true));

        state.SetHidden(1, hidden: true, hiddenOnGog: false);
        state.SetHidden(2, hidden: false, hiddenOnGog: true);

        var reopened = new LocalGameState(FilePath);
        Assert.True(reopened.IsHidden(1, hiddenOnGog: false));
        Assert.False(reopened.IsHidden(2, hiddenOnGog: true));
    }

    [Fact]
    public void Agreeing_with_gog_again_forgets_the_override()
    {
        var state = new LocalGameState(FilePath);
        state.SetHidden(1, hidden: true, hiddenOnGog: false);
        state.SetHidden(1, hidden: false, hiddenOnGog: false);

        Assert.Empty(state.HiddenOverrides());

        // So a game later hidden on GOG's website is hidden here too.
        Assert.True(state.IsHidden(1, hiddenOnGog: true));
    }
}
