// DecompileRegion.java - create missing functions in given address ranges,
// then decompile every function in those ranges to a file.
// Usage: DecompileRegion.java <outfile> <start1> <end1> [<start2> <end2> ...]
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.address.AddressSet;
import ghidra.program.model.address.AddressSpace;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.FunctionIterator;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.listing.Listing;

import java.io.PrintWriter;

public class DecompileRegion extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        if (args.length < 3) {
            println("usage: DecompileRegion.java <outfile> <start> <end> [...]");
            return;
        }
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        AddressSpace space = currentProgram.getAddressFactory().getDefaultAddressSpace();
        Listing listing = currentProgram.getListing();

        for (int i = 1; i + 1 < args.length; i += 2) {
            long s = Long.decode(args[i]);
            long e = Long.decode(args[i + 1]);
            AddressSet set = new AddressSet(space.getAddress(s), space.getAddress(e));
            Instruction insn = listing.getInstructionAt(set.getMinAddress());
            while (insn != null && set.contains(insn.getAddress())) {
                if (monitor.isCancelled()) break;
                if (listing.getFunctionContaining(insn.getAddress()) == null) {
                    Function f = createFunction(insn.getAddress(), null);
                    if (f == null) {
                        insn = listing.getInstructionAfter(insn.getAddress());
                    } else {
                        insn = listing.getInstructionAfter(f.getBody().getMaxAddress());
                    }
                } else {
                    insn = listing.getInstructionAfter(insn.getAddress());
                }
            }
        }

        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        for (int i = 1; i + 1 < args.length; i += 2) {
            long s = Long.decode(args[i]);
            long e = Long.decode(args[i + 1]);
            AddressSet set = new AddressSet(space.getAddress(s), space.getAddress(e));
            FunctionIterator funcs = currentProgram.getFunctionManager().getFunctions(set, true);
            while (funcs.hasNext()) {
                Function f = funcs.next();
                if (!set.contains(f.getEntryPoint())) continue;
                if (monitor.isCancelled()) break;
                DecompileResults res = decomp.decompileFunction(f, 120, monitor);
                w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " ===== */");
                if (res.decompileCompleted()) {
                    w.println(res.getDecompiledFunction().getC());
                } else {
                    w.println("/* decompile failed: " + res.getErrorMessage() + " */");
                }
                w.println();
            }
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0]);
    }
}