using Goggles.Core.Api.CloudStorage.Models;
using Goggles.Core.Saves;

namespace Goggles.Core.Tests.Saves;

public class SaveSyncPlannerTests
{
    private const string Name = "saves/SaveGame.dat";

    private static readonly SyncedFile Synced = new("cloud-hash", Size: 2054, ModifiedUtcTicks: 100);

    [Fact]
    public void A_file_only_on_disk_is_uploaded() =>
        Assert.Equal(SaveSyncAction.Upload, Single(local: Local(), cloud: null, synced: null));

    [Fact]
    public void A_file_only_in_the_cloud_is_downloaded() =>
        Assert.Equal(SaveSyncAction.Download, Single(local: null, cloud: Cloud(), synced: null));

    [Fact]
    public void A_file_on_both_sides_with_no_record_is_a_conflict() =>
        Assert.Equal(SaveSyncAction.Conflict, Single(local: Local(), cloud: Cloud(), synced: null));

    [Fact]
    public void Nothing_happens_when_neither_side_changed() =>
        Assert.Empty(SaveSyncPlanner.Plan([Local()], [Cloud()], Record(Synced)));

    [Fact]
    public void A_newer_local_file_is_uploaded() =>
        Assert.Equal(SaveSyncAction.Upload, Single(Local(modified: 200), Cloud(), Synced));

    [Fact]
    public void A_local_file_that_changed_size_is_uploaded_even_at_the_same_time() =>
        Assert.Equal(SaveSyncAction.Upload, Single(Local(size: 9), Cloud(), Synced));

    [Fact]
    public void A_cloud_file_with_a_new_hash_is_downloaded() =>
        Assert.Equal(SaveSyncAction.Download, Single(Local(), Cloud(hash: "newer"), Synced));

    [Fact]
    public void Changes_on_both_sides_are_a_conflict() =>
        Assert.Equal(SaveSyncAction.Conflict, Single(Local(modified: 200), Cloud(hash: "newer"), Synced));

    [Fact]
    public void A_file_deleted_from_the_cloud_is_uploaded_again_rather_than_deleted_locally() =>
        Assert.Equal(SaveSyncAction.Upload, Single(Local(), cloud: null, Synced));

    [Fact]
    public void A_file_deleted_locally_is_downloaded_again_rather_than_deleted_from_the_cloud() =>
        Assert.Equal(SaveSyncAction.Download, Single(local: null, Cloud(), Synced));

    private static SaveSyncAction Single(LocalSaveFile? local, CloudFile? cloud, SyncedFile? synced)
    {
        var steps = SaveSyncPlanner.Plan(
            local is null ? [] : [local],
            cloud is null ? [] : [cloud],
            synced is null ? new Dictionary<string, SyncedFile>() : Record(synced));
        var step = Assert.Single(steps);
        Assert.Equal(Name, step.Name);
        return step.Action;
    }

    private static LocalSaveFile Local(long size = 2054, long modified = 100) =>
        new(Name, "/saves/SaveGame.dat", size, modified);

    private static CloudFile Cloud(string hash = "cloud-hash") => new() { Name = Name, Hash = hash, Bytes = 385 };

    private static Dictionary<string, SyncedFile> Record(SyncedFile synced) => new() { [Name] = synced };
}
