using System.Net;
using Goggles.Core.Api.Auth;
using Goggles.Core.Api.Catalog;
using Goggles.Core.Api.CloudStorage;
using Goggles.Core.Api.ContentSystem;
using Goggles.Core.Api.Embed;
using Goggles.Core.Api.Gameplay;
using Goggles.Core.Api.RemoteConfig;
using Goggles.Core.Downloads;
using Goggles.Core.Installs;
using Goggles.Core.Library;
using Goggles.Core.Manifests;
using Goggles.Core.Playtime;
using Goggles.Core.Saves;

namespace Goggles.Core;

/// <summary>
/// Everything Goggles talks to, wired together: which clients are authenticated, which are not, and
/// which handler sits in front of each. Built once per application run.
/// </summary>
/// <remarks>
/// This is a composition root rather than a service locator — take what you need from it at start-up
/// and pass those on. It exists so the desktop app and the CLI cannot drift apart in how the stack
/// is assembled.
/// </remarks>
public sealed class GogSession : IDisposable
{
    private readonly HttpClient _authClient;
    private readonly HttpClient _embedClient;
    private readonly HttpClient _gameplayClient;
    private readonly HttpClient _galaxyGameplayClient;
    private readonly HttpClient _contentSystemClient;
    private readonly HttpClient _cdnClient;
    private readonly HttpClient _catalogClient;
    private readonly HttpClient _remoteConfigClient;
    private readonly HttpClient _cloudStorageClient;

    private GogSession(
        ITokenStore store,
        DownloadOptions? downloadOptions,
        Func<HttpMessageHandler, HttpMessageHandler>? decorateTransport)
    {
        Tokens = store;

        // The token endpoint is unauthenticated, so AuthService gets a plain client of its own —
        // routing it through GogAuthHandler would recurse.
        _authClient = CreateClient(decorateTransport);
        Auth = new AuthService(_authClient, store);

        _embedClient = CreateClient(decorateTransport, new GogAuthHandler(Auth));
        Embed = new EmbedClient(_embedClient);
        Library = new LibrarySyncService(Embed);

        _gameplayClient = CreateClient(decorateTransport, new GogAuthHandler(Auth));
        Gameplay = new GameplayClient(_gameplayClient);
        Playtime = new PlaytimeReporter(Gameplay, store);
        Stats = new GameStatsCache(Gameplay);

        // Signed with each game's own token rather than ours, so it must not go through GogAuthHandler.
        _galaxyGameplayClient = CreateClient(decorateTransport);
        GalaxyGameplay = new GalaxyGameplayClient(_galaxyGameplayClient);

        _contentSystemClient = CreateClient(decorateTransport, new GogAuthHandler(Auth));
        Builds = new BuildsClient(_contentSystemClient);
        SecureLinks = new SecureLinkClient(_contentSystemClient);

        // The CDN serves public, signed URLs: no bearer token belongs on these requests.
        _cdnClient = CreateClient(decorateTransport: null);
        Cdn = new CdnClient(_cdnClient);

        // The store catalogue is public: no bearer token, so nothing about the account goes with it.
        _catalogClient = CreateClient(decorateTransport);
        Catalog = new CatalogClient(_catalogClient);
        BoxArt = new BoxArtIndex(Catalog);

        // Public, like the catalogue.
        _remoteConfigClient = CreateClient(decorateTransport);

        // Signed with each game's own token, and left compressed: cloud saves are stored gzipped and
        // CloudStorageClient inflates them itself.
        _cloudStorageClient = CreateClient(decorateTransport, decompress: false);
        SaveSync = new SaveSyncService(
            Auth, new RemoteConfigClient(_remoteConfigClient), new CloudStorageClient(_cloudStorageClient));

        Manifests = new ManifestResolver(Builds, Cdn);
        Downloads = new DownloadEngine(_cdnClient, new SecureLinkProvider(SecureLinks), downloadOptions);
    }

    public ITokenStore Tokens { get; }

    public AuthService Auth { get; }

    public EmbedClient Embed { get; }

    public LibrarySyncService Library { get; }

    /// <summary>The last library sync on disk. Nothing is read or written until it is asked to.</summary>
    public LibraryCache LibraryCache { get; } = new();

    public GameplayClient Gameplay { get; }

    public GameStatsCache Stats { get; }

    /// <summary>Reports play sessions to GOG, queueing them while offline.</summary>
    public PlaytimeReporter Playtime { get; }

    /// <summary>Installs that started and never completed, so they do not count as installed.</summary>
    public UnfinishedInstalls UnfinishedInstalls { get; } = new();

    /// <summary>Applies Windows builds' install scripts, and says where their support files go.</summary>
    public Setup.GameSetup Setup { get; } = new(new Setup.SetupRecord());

    /// <summary>gameplay.gog.com as games see it, for the Galaxy Communication Service.</summary>
    public GalaxyGameplayClient GalaxyGameplay { get; }

    public BuildsClient Builds { get; }

    public SecureLinkClient SecureLinks { get; }

    public CdnClient Cdn { get; }

    public CatalogClient Catalog { get; }

    /// <summary>Portrait covers for the library grid, looked up once each and kept on disk.</summary>
    public BoxArtIndex BoxArt { get; }

    /// <summary>Favourites and last-played times, which GOG does not keep.</summary>
    public LocalGameState GameState { get; } = new();

    public ManifestResolver Manifests { get; }

    /// <summary>Cloud saves, synced around a play session.</summary>
    public SaveSyncService SaveSync { get; }

    public DownloadEngine Downloads { get; }

    /// <param name="store">Where credentials live. Defaults to <see cref="FileTokenStore"/>.</param>
    /// <param name="downloadOptions">Download tuning, or null for the defaults.</param>
    /// <param name="decorateTransport">
    /// Wraps the transport of every authenticated client — used by the CLI to dump raw responses.
    /// </param>
    public static GogSession Create(
        ITokenStore? store = null,
        DownloadOptions? downloadOptions = null,
        Func<HttpMessageHandler, HttpMessageHandler>? decorateTransport = null) =>
        new(store ?? new FileTokenStore(), downloadOptions, decorateTransport);

    public void Dispose()
    {
        _authClient.Dispose();
        _embedClient.Dispose();
        _gameplayClient.Dispose();
        _galaxyGameplayClient.Dispose();
        _contentSystemClient.Dispose();
        _cdnClient.Dispose();
        _catalogClient.Dispose();
        _remoteConfigClient.Dispose();
        _cloudStorageClient.Dispose();
        Stats.Dispose();
        BoxArt.Dispose();
    }

    private static HttpClient CreateClient(
        Func<HttpMessageHandler, HttpMessageHandler>? decorateTransport,
        DelegatingHandler? outer = null,
        bool decompress = true)
    {
        HttpMessageHandler transport = new SocketsHttpHandler
        {
            AutomaticDecompression = decompress ? DecompressionMethods.All : DecompressionMethods.None,
        };

        if (decorateTransport is not null)
        {
            transport = decorateTransport(transport);
        }

        if (outer is not null)
        {
            outer.InnerHandler = transport;
            transport = outer;
        }

        var client = new HttpClient(transport);
        client.DefaultRequestHeaders.UserAgent.ParseAdd("Goggles/0.1");

        return client;
    }
}
